package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/credentials"
	"github.com/aws/aws-sdk-go/aws/session"
	"github.com/aws/aws-sdk-go/service/s3"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/nats-io/nats.go"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

const (
	ClientTimeout      = 90 * time.Second // 3 heartbeat intervals
	HeartbeatSubject   = "filetransfer.heartbeat.>"
	RequestSubjectTmpl = "filetransfer.requests.%s.%s"
	PresignedURLExpiry = 15 * time.Minute // S3 URL expiry time
)

// Prometheus metrics
var (
	// Client metrics
	connectedClients = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "filetransfer_connected_clients_total",
			Help: "Number of currently connected clients",
		},
		[]string{"tenant"},
	)

	clientRegistrations = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "filetransfer_client_registrations_total",
			Help: "Total number of client registrations",
		},
		[]string{"tenant"},
	)

	clientDisconnections = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "filetransfer_client_disconnections_total",
			Help: "Total number of client disconnections",
		},
		[]string{"tenant"},
	)

	// Heartbeat metrics
	heartbeatsReceived = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "filetransfer_heartbeats_received_total",
			Help: "Total number of heartbeats received",
		},
		[]string{"tenant", "client"},
	)

	heartbeatLatency = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "filetransfer_heartbeat_latency_seconds",
			Help:    "Heartbeat processing latency",
			Buckets: prometheus.DefBuckets,
		},
		[]string{"tenant"},
	)

	// Upload metrics (S3)
	uploadsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "filetransfer_uploads_total",
			Help: "Total number of upload requests",
		},
		[]string{"tenant", "client", "status"},
	)

	uploadDuration = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "filetransfer_upload_duration_seconds",
			Help:    "Upload duration in seconds",
			Buckets: []float64{1, 5, 10, 30, 60, 120, 300, 600},
		},
		[]string{"tenant", "client"},
	)

	uploadBytesTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "filetransfer_upload_bytes_total",
			Help: "Total bytes uploaded",
		},
		[]string{"tenant", "client"},
	)

	presignedURLsGenerated = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "filetransfer_presigned_urls_generated_total",
			Help: "Total number of pre-signed URLs generated",
		},
		[]string{"tenant", "client"},
	)

	// NATS metrics
	natsConnected = promauto.NewGauge(
		prometheus.GaugeOpts{
			Name: "filetransfer_server_nats_connected",
			Help: "NATS connection status (1 = connected, 0 = disconnected)",
		},
	)

	natsReconnections = promauto.NewCounter(
		prometheus.CounterOpts{
			Name: "filetransfer_server_nats_reconnections_total",
			Help: "Total number of NATS reconnections",
		},
	)

	// HTTP metrics
	httpRequestsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "filetransfer_http_requests_total",
			Help: "Total number of HTTP requests",
		},
		[]string{"method", "endpoint", "status"},
	)

	httpRequestDuration = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "filetransfer_http_request_duration_seconds",
			Help:    "HTTP request duration in seconds",
			Buckets: prometheus.DefBuckets,
		},
		[]string{"method", "endpoint"},
	)
)

// Message types
type Message struct {
	Type      string      `json:"type"`
	RequestID string      `json:"request_id,omitempty"`
	Payload   interface{} `json:"payload,omitempty"`
}

type FileUploadRequest struct {
	FilePath  string `json:"file_path"`
	UploadURL string `json:"upload_url"`
	S3Key     string `json:"s3_key"`
}

type S3EventNotification struct {
	RequestID string `json:"request_id"`
	TenantID  string `json:"tenant_id"`
	ClientID  string `json:"client_id"`
	S3Key     string `json:"s3_key"`
	Bucket    string `json:"bucket"`
	FileSize  int64  `json:"file_size"`
	Status    string `json:"status"` // "success" or "error"
	Error     string `json:"error,omitempty"`
}

type ClientInfo struct {
	TenantID  string    `json:"tenant_id"`
	ClientID  string    `json:"client_id"`
	LastSeen  time.Time `json:"last_seen"`
	Status    string    `json:"status"`
	IPAddress string    `json:"ip_address,omitempty"`
}

type UploadRequest struct {
	RequestID    string    `json:"request_id"`
	TenantID     string    `json:"tenant_id"`
	ClientID     string    `json:"client_id"`
	FilePath     string    `json:"file_path"`
	S3Key        string    `json:"s3_key"`
	Status       string    `json:"status"` // "pending", "uploading", "completed", "failed"
	ErrorMessage string    `json:"error_message,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
	FileSize     int64     `json:"file_size,omitempty"`
}

type Server struct {
	nc             *nats.Conn
	s3Client       *s3.S3
	s3Bucket       string
	clients        map[string]ClientInfo // key: "tenant:client"
	uploadRequests map[string]*UploadRequest
	mu             sync.RWMutex
	httpPort       string
}

func NewServer(natsURL, s3Endpoint, s3Region, s3Bucket, httpPort string, s3ForcePathStyle bool) (*Server, error) {
	// Connect to NATS
	nc, err := nats.Connect(natsURL,
		nats.ReconnectWait(2*time.Second),
		nats.MaxReconnects(-1),
		nats.DisconnectErrHandler(func(nc *nats.Conn, err error) {
			if err != nil {
				log.Printf("Disconnected from NATS: %v", err)
			}
			natsConnected.Set(0)
		}),
		nats.ReconnectHandler(func(nc *nats.Conn) {
			log.Printf("Reconnected to NATS: %s", nc.ConnectedUrl())
			natsConnected.Set(1)
			natsReconnections.Inc()
		}),
		nats.ClosedHandler(func(nc *nats.Conn) {
			log.Printf("NATS connection closed")
			natsConnected.Set(0)
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to NATS: %w", err)
	}

	natsConnected.Set(1)
	log.Printf("Server connected to NATS: %s", natsURL)

	// Initialize S3 client (LocalStack compatible)
	sess, err := session.NewSession(&aws.Config{
		Region:           aws.String(s3Region),
		Endpoint:         aws.String(s3Endpoint),
		S3ForcePathStyle: aws.Bool(s3ForcePathStyle),
		Credentials:      credentials.NewStaticCredentials("test", "test", ""),
	})
	if err != nil {
		nc.Close()
		return nil, fmt.Errorf("failed to create AWS session: %w", err)
	}

	s3Client := s3.New(sess)
	log.Printf("S3 client initialized (endpoint: %s, bucket: %s)", s3Endpoint, s3Bucket)

	s := &Server{
		nc:             nc,
		s3Client:       s3Client,
		s3Bucket:       s3Bucket,
		clients:        make(map[string]ClientInfo),
		uploadRequests: make(map[string]*UploadRequest),
		httpPort:       httpPort,
	}

	// Subscribe to heartbeat messages
	if _, err := nc.Subscribe(HeartbeatSubject, s.handleHeartbeat); err != nil {
		nc.Close()
		return nil, fmt.Errorf("failed to subscribe to heartbeats: %w", err)
	}

	log.Printf("Subscribed to heartbeat subject: %s", HeartbeatSubject)

	// Subscribe to upload status messages from clients
	if _, err := nc.Subscribe("filetransfer.upload.status.>", s.handleUploadStatus); err != nil {
		nc.Close()
		return nil, fmt.Errorf("failed to subscribe to upload status: %w", err)
	}

	log.Printf("Subscribed to upload status subject: filetransfer.upload.status.>")

	// Start cleanup routine
	go s.cleanupStaleClients()

	// Start S3 upload monitoring (polls for completed uploads)
	go s.monitorS3Uploads()

	log.Printf("Server ready on port %s", httpPort)

	return s, nil
}

func (s *Server) handleHeartbeat(msg *nats.Msg) {
	startTime := time.Now()

	var heartbeat Message
	if err := json.Unmarshal(msg.Data, &heartbeat); err != nil {
		log.Printf("Failed to unmarshal heartbeat: %v", err)
		return
	}

	// Extract client info
	payload, ok := heartbeat.Payload.(map[string]interface{})
	if !ok {
		log.Printf("Invalid heartbeat payload")
		return
	}

	tenantID, _ := payload["tenant"].(string)
	clientID, _ := payload["client"].(string)

	if tenantID == "" || clientID == "" {
		log.Printf("Missing tenant or client ID in heartbeat")
		return
	}

	key := fmt.Sprintf("%s:%s", tenantID, clientID)

	s.mu.Lock()
	_, exists := s.clients[key]
	if !exists {
		connectedClients.WithLabelValues(tenantID).Inc()
		clientRegistrations.WithLabelValues(tenantID).Inc()
		log.Printf("Client registered: %s/%s", tenantID, clientID)
	}

	s.clients[key] = ClientInfo{
		TenantID: tenantID,
		ClientID: clientID,
		LastSeen: time.Now(),
		Status:   "online",
	}
	s.mu.Unlock()

	heartbeatsReceived.WithLabelValues(tenantID, clientID).Inc()
	heartbeatLatency.WithLabelValues(tenantID).Observe(time.Since(startTime).Seconds())

	// Send acknowledgment
	response := Message{
		Type: "heartbeat_ack",
	}
	responseData, _ := json.Marshal(response)
	msg.Respond(responseData)

	if !exists {
		log.Printf("Client %s/%s is now online", tenantID, clientID)
	}
}

func (s *Server) handleUploadStatus(msg *nats.Msg) {
	var statusMsg Message
	if err := json.Unmarshal(msg.Data, &statusMsg); err != nil {
		log.Printf("Failed to unmarshal upload status: %v", err)
		return
	}

	if statusMsg.Type != "upload_status" {
		return
	}

	// Extract status info
	payload, ok := statusMsg.Payload.(map[string]interface{})
	if !ok {
		log.Printf("Invalid upload status payload")
		return
	}

	tenantID, _ := payload["tenant"].(string)
	clientID, _ := payload["client"].(string)
	status, _ := payload["status"].(string)
	errorMsg, _ := payload["error"].(string)

	if statusMsg.RequestID == "" {
		log.Printf("Missing request ID in upload status")
		return
	}

	// Update upload request
	s.mu.Lock()
	uploadReq, exists := s.uploadRequests[statusMsg.RequestID]
	if !exists {
		s.mu.Unlock()
		log.Printf("Upload request not found for status update: %s", statusMsg.RequestID)
		return
	}

	uploadReq.Status = status
	uploadReq.ErrorMessage = errorMsg
	uploadReq.UpdatedAt = time.Now()
	s.mu.Unlock()

	uploadsTotal.WithLabelValues(tenantID, clientID, "client_error").Inc()
	log.Printf("Upload failed (client-reported) [%s]: %s/%s - %s", statusMsg.RequestID, tenantID, clientID, errorMsg)
}

func (s *Server) cleanupStaleClients() {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for range ticker.C {
		s.mu.Lock()
		now := time.Now()
		for key, client := range s.clients {
			if now.Sub(client.LastSeen) > ClientTimeout {
				log.Printf("Client timeout: %s/%s", client.TenantID, client.ClientID)
				connectedClients.WithLabelValues(client.TenantID).Dec()
				clientDisconnections.WithLabelValues(client.TenantID).Inc()
				delete(s.clients, key)
			}
		}
		s.mu.Unlock()
	}
}

func (s *Server) monitorS3Uploads() {
	// Poll S3 every 5 seconds to check for completed uploads
	// In production, this would be replaced by S3 Event Notifications via EventBridge
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	log.Printf("Started S3 upload monitoring (polling every 5s)")

	for range ticker.C {
		s.mu.Lock()
		pendingRequests := make([]*UploadRequest, 0)
		for _, req := range s.uploadRequests {
			if req.Status == "pending" {
				pendingRequests = append(pendingRequests, req)
			}
		}
		s.mu.Unlock()

		// Check each pending upload in S3
		for _, req := range pendingRequests {
			s.checkS3Upload(req)
		}
	}
}

func (s *Server) checkS3Upload(req *UploadRequest) {
	// Check if file exists in S3
	result, err := s.s3Client.HeadObject(&s3.HeadObjectInput{
		Bucket: aws.String(s.s3Bucket),
		Key:    aws.String(req.S3Key),
	})

	if err != nil {
		// File not yet uploaded or error
		// Check if request is too old (timeout after 120 minutes)
		if time.Since(req.CreatedAt) > 120*time.Minute {
			s.mu.Lock()
			req.Status = "failed"
			req.ErrorMessage = "Upload timeout: file not found in S3 after 120 minutes"
			req.UpdatedAt = time.Now()
			s.mu.Unlock()

			uploadsTotal.WithLabelValues(req.TenantID, req.ClientID, "timeout").Inc()
			log.Printf("Upload timeout [%s]: %s/%s", req.RequestID, req.TenantID, req.ClientID)
		}
		return
	}

	// File exists! Mark as completed
	fileSize := *result.ContentLength

	s.mu.Lock()
	req.Status = "completed"
	req.FileSize = fileSize
	req.UpdatedAt = time.Now()
	s.mu.Unlock()

	duration := time.Since(req.CreatedAt).Seconds()
	uploadsTotal.WithLabelValues(req.TenantID, req.ClientID, "success").Inc()
	uploadBytesTotal.WithLabelValues(req.TenantID, req.ClientID).Add(float64(fileSize))
	uploadDuration.WithLabelValues(req.TenantID, req.ClientID).Observe(duration)

	log.Printf("Upload completed [%s]: %s/%s - %d bytes in %.1fs",
		req.RequestID, req.TenantID, req.ClientID, fileSize, duration)
}

func (s *Server) generatePresignedURL(requestID, tenantID, clientID, filePath string) (string, string, error) {
	// Extract filename from path
	filename := filePath
	if idx := strings.LastIndex(filePath, "/"); idx != -1 {
		filename = filePath[idx+1:]
	}

	// Generate S3 key: tenant/client/timestamp/filename
	s3Key := fmt.Sprintf("%s/%s/%d/%s", tenantID, clientID, time.Now().Unix(), filename)

	// Generate pre-signed PUT URL
	req, _ := s.s3Client.PutObjectRequest(&s3.PutObjectInput{
		Bucket: aws.String(s.s3Bucket),
		Key:    aws.String(s3Key),
	})

	urlStr, err := req.Presign(PresignedURLExpiry)
	if err != nil {
		return "", "", fmt.Errorf("failed to generate pre-signed URL: %w", err)
	}

	presignedURLsGenerated.WithLabelValues(tenantID, clientID).Inc()
	log.Printf("Generated pre-signed URL for %s/%s (request: %s, expires in %v)", tenantID, clientID, requestID, PresignedURLExpiry)

	return urlStr, s3Key, nil
}

func (s *Server) requestFileUpload(tenantID, clientID, filePath string) (string, error) {
	// Check if client is online
	s.mu.RLock()
	key := fmt.Sprintf("%s:%s", tenantID, clientID)
	client, exists := s.clients[key]
	s.mu.RUnlock()

	if !exists {
		return "", fmt.Errorf("client not found or offline: %s/%s", tenantID, clientID)
	}

	if time.Since(client.LastSeen) > ClientTimeout {
		return "", fmt.Errorf("client stale: %s/%s", tenantID, clientID)
	}

	// Generate request ID
	requestID := uuid.New().String()

	// Generate pre-signed URL
	uploadURL, s3Key, err := s.generatePresignedURL(requestID, tenantID, clientID, filePath)
	if err != nil {
		return "", err
	}

	// Store upload request
	s.mu.Lock()
	s.uploadRequests[requestID] = &UploadRequest{
		RequestID: requestID,
		TenantID:  tenantID,
		ClientID:  clientID,
		FilePath:  filePath,
		S3Key:     s3Key,
		Status:    "pending",
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	s.mu.Unlock()

	// Send request to client via NATS
	requestSubject := fmt.Sprintf(RequestSubjectTmpl, tenantID, clientID)
	requestMsg := Message{
		Type:      "file_upload_request",
		RequestID: requestID,
		Payload: FileUploadRequest{
			FilePath:  filePath,
			UploadURL: uploadURL,
			S3Key:     s3Key,
		},
	}

	requestData, _ := json.Marshal(requestMsg)
	if err := s.nc.Publish(requestSubject, requestData); err != nil {
		return "", fmt.Errorf("failed to send upload request: %w", err)
	}

	log.Printf("Upload request sent to %s/%s (request: %s, file: %s)", tenantID, clientID, requestID, filePath)

	return requestID, nil
}

func (s *Server) handleS3Event(c *gin.Context) {
	var event S3EventNotification
	if err := c.ShouldBindJSON(&event); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid event payload"})
		return
	}

	log.Printf("Received S3 event: request=%s, tenant=%s, client=%s, status=%s",
		event.RequestID, event.TenantID, event.ClientID, event.Status)

	// Update upload request
	s.mu.Lock()
	uploadReq, exists := s.uploadRequests[event.RequestID]
	if !exists {
		s.mu.Unlock()
		log.Printf("Upload request not found: %s", event.RequestID)
		c.JSON(http.StatusNotFound, gin.H{"error": "upload request not found"})
		return
	}

	uploadReq.UpdatedAt = time.Now()
	uploadReq.FileSize = event.FileSize

	if event.Status == "success" {
		uploadReq.Status = "completed"
		uploadsTotal.WithLabelValues(event.TenantID, event.ClientID, "success").Inc()
		uploadBytesTotal.WithLabelValues(event.TenantID, event.ClientID).Add(float64(event.FileSize))
		uploadDuration.WithLabelValues(event.TenantID, event.ClientID).Observe(time.Since(uploadReq.CreatedAt).Seconds())
		log.Printf("Upload completed: %s/%s (request: %s, size: %d bytes)",
			event.TenantID, event.ClientID, event.RequestID, event.FileSize)
	} else {
		uploadReq.Status = "failed"
		uploadsTotal.WithLabelValues(event.TenantID, event.ClientID, "error").Inc()
		log.Printf("Upload failed: %s/%s (request: %s, error: %s)",
			event.TenantID, event.ClientID, event.RequestID, event.Error)
	}
	s.mu.Unlock()

	c.JSON(http.StatusOK, gin.H{"status": "event processed"})
}

func (s *Server) setupHTTPServer() *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	router := gin.Default()

	// Prometheus metrics endpoint
	router.GET("/metrics", gin.WrapH(promhttp.Handler()))

	// Health check
	router.GET("/health", func(c *gin.Context) {
		s.mu.RLock()
		clientCount := len(s.clients)
		s.mu.RUnlock()

		c.JSON(http.StatusOK, gin.H{
			"status":    "healthy",
			"nats":      s.nc.IsConnected(),
			"clients":   clientCount,
			"timestamp": time.Now().Unix(),
		})
	})

	// API endpoints
	api := router.Group("/api")
	{
		// List connected clients
		api.GET("/clients", func(c *gin.Context) {
			s.mu.RLock()
			clients := make([]ClientInfo, 0, len(s.clients))
			for _, client := range s.clients {
				clients = append(clients, client)
			}
			s.mu.RUnlock()

			c.JSON(http.StatusOK, gin.H{
				"clients": clients,
				"count":   len(clients),
			})
		})

		// Request file upload from client
		api.POST("/upload/request", func(c *gin.Context) {
			var req struct {
				TenantID string `json:"tenant_id" binding:"required"`
				ClientID string `json:"client_id" binding:"required"`
				FilePath string `json:"file_path" binding:"required"`
			}

			if err := c.ShouldBindJSON(&req); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return
			}

			requestID, err := s.requestFileUpload(req.TenantID, req.ClientID, req.FilePath)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}

			c.JSON(http.StatusOK, gin.H{
				"request_id": requestID,
				"status":     "request sent",
			})
		})

		// Get upload request status
		api.GET("/upload/status/:request_id", func(c *gin.Context) {
			requestID := c.Param("request_id")

			s.mu.RLock()
			uploadReq, exists := s.uploadRequests[requestID]
			s.mu.RUnlock()

			if !exists {
				c.JSON(http.StatusNotFound, gin.H{"error": "upload request not found"})
				return
			}

			c.JSON(http.StatusOK, uploadReq)
		})

		// List all upload requests
		api.GET("/upload/requests", func(c *gin.Context) {
			s.mu.RLock()
			requests := make([]*UploadRequest, 0, len(s.uploadRequests))
			for _, req := range s.uploadRequests {
				requests = append(requests, req)
			}
			s.mu.RUnlock()

			c.JSON(http.StatusOK, gin.H{
				"requests": requests,
				"count":    len(requests),
			})
		})

		// Webhook endpoint for S3 event simulation
		api.POST("/webhook/s3-event", s.handleS3Event)
	}

	return router
}

func (s *Server) Start() error {
	router := s.setupHTTPServer()

	server := &http.Server{
		Addr:    ":" + s.httpPort,
		Handler: router,
	}

	// Start HTTP server in goroutine
	go func() {
		log.Printf("HTTP server listening on port %s", s.httpPort)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("HTTP server error: %v", err)
		}
	}()

	// Wait for interrupt signal
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	<-sigChan

	log.Println("Shutting down server...")

	// Shutdown HTTP server
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		log.Printf("HTTP server shutdown error: %v", err)
	}

	// Close NATS connection
	s.nc.Close()

	log.Println("Server stopped")
	return nil
}

func main() {
	natsURL := flag.String("nats", "nats://localhost:4222", "NATS server URL")
	s3Endpoint := flag.String("s3-endpoint", "http://localhost:4566", "S3 endpoint (LocalStack)")
	s3Region := flag.String("s3-region", "us-east-1", "S3 region")
	s3Bucket := flag.String("s3-bucket", "file-transfers", "S3 bucket name")
	s3ForcePathStyle := flag.Bool("s3-force-path-style", true, "Force S3 path style (for LocalStack)")
	httpPort := flag.String("http-port", "8080", "HTTP server port")
	flag.Parse()

	server, err := NewServer(*natsURL, *s3Endpoint, *s3Region, *s3Bucket, *httpPort, *s3ForcePathStyle)
	if err != nil {
		log.Fatalf("Failed to create server: %v", err)
	}

	if err := server.Start(); err != nil {
		log.Fatalf("Server error: %v", err)
	}
}

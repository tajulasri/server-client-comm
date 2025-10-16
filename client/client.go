package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

const (
	HeartbeatInterval    = 30 * time.Second
	HeartbeatSubjectTmpl = "filetransfer.heartbeat.%s.%s"
	RequestSubjectTmpl   = "filetransfer.requests.%s.%s"
)

// Prometheus metrics
var (
	// NATS metrics
	natsConnected = promauto.NewGauge(
		prometheus.GaugeOpts{
			Name: "filetransfer_client_nats_connected",
			Help: "NATS connection status (1 = connected, 0 = disconnected)",
		},
	)

	natsReconnections = promauto.NewCounter(
		prometheus.CounterOpts{
			Name: "filetransfer_client_nats_reconnections_total",
			Help: "Total number of NATS reconnections",
		},
	)

	// Heartbeat metrics
	heartbeatsSent = promauto.NewCounter(
		prometheus.CounterOpts{
			Name: "filetransfer_client_heartbeats_sent_total",
			Help: "Total number of heartbeats sent",
		},
	)

	heartbeatsFailed = promauto.NewCounter(
		prometheus.CounterOpts{
			Name: "filetransfer_client_heartbeats_failed_total",
			Help: "Total number of failed heartbeats",
		},
	)

	heartbeatLatency = promauto.NewHistogram(
		prometheus.HistogramOpts{
			Name:    "filetransfer_client_heartbeat_latency_seconds",
			Help:    "Heartbeat round-trip latency",
			Buckets: prometheus.DefBuckets,
		},
	)

	// Upload metrics
	uploadsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "filetransfer_client_uploads_total",
			Help: "Total number of file upload requests",
		},
		[]string{"status"},
	)

	uploadDuration = promauto.NewHistogram(
		prometheus.HistogramOpts{
			Name:    "filetransfer_client_upload_duration_seconds",
			Help:    "Upload duration in seconds",
			Buckets: []float64{1, 5, 10, 30, 60, 120, 300, 600},
		},
	)

	uploadBytesTotal = promauto.NewCounter(
		prometheus.CounterOpts{
			Name: "filetransfer_client_upload_bytes_total",
			Help: "Total bytes uploaded",
		},
	)

	uploadSpeed = promauto.NewHistogram(
		prometheus.HistogramOpts{
			Name:    "filetransfer_client_upload_speed_mbps",
			Help:    "Upload speed in MB/s",
			Buckets: []float64{0.1, 0.5, 1, 5, 10, 20, 50, 100},
		},
	)

	activeUploads = promauto.NewGauge(
		prometheus.GaugeOpts{
			Name: "filetransfer_client_active_uploads",
			Help: "Number of currently active uploads",
		},
	)

	// File request metrics
	fileRequestsReceived = promauto.NewCounter(
		prometheus.CounterOpts{
			Name: "filetransfer_client_file_requests_received_total",
			Help: "Total number of file requests received",
		},
	)

	fileNotFoundErrors = promauto.NewCounter(
		prometheus.CounterOpts{
			Name: "filetransfer_client_file_not_found_errors_total",
			Help: "Total number of file not found errors",
		},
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

type Client struct {
	nc          *nats.Conn
	tenantID    string
	clientID    string
	metricsPort string
}

func NewClient(natsURL, tenantID, clientID, metricsPort string) (*Client, error) {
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
	log.Printf("Connected to NATS: %s", natsURL)

	c := &Client{
		nc:          nc,
		tenantID:    tenantID,
		clientID:    clientID,
		metricsPort: metricsPort,
	}

	// Subscribe to file upload requests
	requestSubject := fmt.Sprintf(RequestSubjectTmpl, tenantID, clientID)
	if _, err := nc.Subscribe(requestSubject, c.handleFileUploadRequest); err != nil {
		nc.Close()
		return nil, fmt.Errorf("failed to subscribe to requests: %w", err)
	}

	log.Printf("Client subscribed to: %s", requestSubject)

	// Send immediate heartbeat to register instantly
	c.sendSingleHeartbeat()

	// Start heartbeat loop
	go c.sendHeartbeats()

	// Start metrics server
	if metricsPort != "" {
		go c.startMetricsServer()
	}

	log.Printf("Client %s ready (tenant: %s)", clientID, tenantID)

	return c, nil
}

func (c *Client) startMetricsServer() {
	http.Handle("/metrics", promhttp.Handler())
	http.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if c.nc.IsConnected() {
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"status":"healthy","nats":true}`))
		} else {
			w.WriteHeader(http.StatusServiceUnavailable)
			w.Write([]byte(`{"status":"unhealthy","nats":false}`))
		}
	})

	log.Printf("Metrics server listening on port %s", c.metricsPort)
	if err := http.ListenAndServe(":"+c.metricsPort, nil); err != nil {
		log.Printf("Metrics server error: %v", err)
	}
}

func (c *Client) sendSingleHeartbeat() {
	subject := fmt.Sprintf(HeartbeatSubjectTmpl, c.tenantID, c.clientID)
	startTime := time.Now()

	msg := Message{
		Type: "heartbeat",
		Payload: map[string]string{
			"tenant": c.tenantID,
			"client": c.clientID,
			"status": "online",
		},
	}

	data, _ := json.Marshal(msg)
	resp, err := c.nc.Request(subject, data, 5*time.Second)
	if err != nil {
		log.Printf("Initial heartbeat failed: %v", err)
		heartbeatsFailed.Inc()
		return
	}

	var respMsg Message
	if err := json.Unmarshal(resp.Data, &respMsg); err != nil {
		log.Printf("Failed to unmarshal heartbeat response: %v", err)
		heartbeatsFailed.Inc()
		return
	}

	latency := time.Since(startTime).Seconds()
	heartbeatsSent.Inc()
	heartbeatLatency.Observe(latency)

	log.Printf("Initial heartbeat sent, response: %s", respMsg.Type)
}

func (c *Client) sendHeartbeats() {
	ticker := time.NewTicker(HeartbeatInterval)
	defer ticker.Stop()

	subject := fmt.Sprintf(HeartbeatSubjectTmpl, c.tenantID, c.clientID)

	for range ticker.C {
		startTime := time.Now()

		msg := Message{
			Type: "heartbeat",
			Payload: map[string]string{
				"tenant": c.tenantID,
				"client": c.clientID,
				"status": "online",
			},
		}

		data, _ := json.Marshal(msg)
		resp, err := c.nc.Request(subject, data, 5*time.Second)
		if err != nil {
			log.Printf("Heartbeat failed: %v", err)
			heartbeatsFailed.Inc()
			continue
		}

		var respMsg Message
		if err := json.Unmarshal(resp.Data, &respMsg); err != nil {
			log.Printf("Failed to unmarshal heartbeat response: %v", err)
			heartbeatsFailed.Inc()
			continue
		}

		latency := time.Since(startTime).Seconds()
		heartbeatsSent.Inc()
		heartbeatLatency.Observe(latency)

		log.Printf("Heartbeat sent, response: %s", respMsg.Type)
	}
}

func (c *Client) handleFileUploadRequest(msg *nats.Msg) {
	fileRequestsReceived.Inc()

	var reqMsg Message
	if err := json.Unmarshal(msg.Data, &reqMsg); err != nil {
		log.Printf("Failed to unmarshal file upload request: %v", err)
		return
	}

	log.Printf("Received message type: '%s' (len=%d)", reqMsg.Type, len(reqMsg.Type))

	if reqMsg.Type != "file_upload_request" {
		log.Printf("Unexpected message type: '%s' (expected 'file_upload_request')", reqMsg.Type)
		return
	}

	// Parse file upload request
	var uploadReq FileUploadRequest
	payloadBytes, _ := json.Marshal(reqMsg.Payload)
	if err := json.Unmarshal(payloadBytes, &uploadReq); err != nil {
		log.Printf("Failed to unmarshal upload request payload: %v", err)
		return
	}

	log.Printf("File upload request received [%s]: %s -> %s", reqMsg.RequestID, uploadReq.FilePath, uploadReq.S3Key)

	// Upload file to S3
	if err := c.uploadFileToS3(reqMsg.RequestID, uploadReq.FilePath, uploadReq.UploadURL); err != nil {
		log.Printf("Failed to upload file [%s]: %v", reqMsg.RequestID, err)
		// Notify server about the error
		c.reportUploadError(reqMsg.RequestID, err)
	}
}

func (c *Client) reportUploadError(requestID string, uploadErr error) {
	subject := fmt.Sprintf("filetransfer.upload.status.%s.%s", c.tenantID, c.clientID)

	statusMsg := Message{
		Type:      "upload_status",
		RequestID: requestID,
		Payload: map[string]interface{}{
			"tenant":  c.tenantID,
			"client":  c.clientID,
			"status":  "failed",
			"error":   uploadErr.Error(),
			"message": "Client-side upload error",
		},
	}

	data, _ := json.Marshal(statusMsg)
	if err := c.nc.Publish(subject, data); err != nil {
		log.Printf("Failed to report upload error to server [%s]: %v", requestID, err)
	} else {
		log.Printf("Reported upload error to server [%s]", requestID)
	}
}

func (c *Client) uploadFileToS3(requestID, filePath, uploadURL string) error {
	startTime := time.Now()
	activeUploads.Inc()
	defer activeUploads.Dec()

	// Open file
	file, err := os.Open(filePath)
	if err != nil {
		uploadsTotal.WithLabelValues("file_not_found").Inc()
		fileNotFoundErrors.Inc()
		return fmt.Errorf("file not found: %w", err)
	}
	defer file.Close()

	// Get file size
	fileInfo, err := file.Stat()
	if err != nil {
		uploadsTotal.WithLabelValues("stat_error").Inc()
		return fmt.Errorf("failed to stat file: %w", err)
	}
	fileSize := fileInfo.Size()

	log.Printf("Starting S3 upload [%s]: %d bytes", requestID, fileSize)

	// Read file into memory (for small files)
	// For larger files, you'd want to use multipart upload or streaming
	fileData, err := io.ReadAll(file)
	if err != nil {
		uploadsTotal.WithLabelValues("read_error").Inc()
		return fmt.Errorf("failed to read file: %w", err)
	}

	// Create HTTP PUT request
	req, err := http.NewRequest("PUT", uploadURL, bytes.NewReader(fileData))
	if err != nil {
		uploadsTotal.WithLabelValues("request_error").Inc()
		return fmt.Errorf("failed to create HTTP request: %w", err)
	}

	req.Header.Set("Content-Type", "application/octet-stream")
	req.ContentLength = fileSize

	// Execute request
	client := &http.Client{
		Timeout: 120 * time.Minute, // 2 hours for large file uploads
	}

	resp, err := client.Do(req)
	if err != nil {
		uploadsTotal.WithLabelValues("upload_error").Inc()
		return fmt.Errorf("failed to upload file: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		uploadsTotal.WithLabelValues("http_error").Inc()
		return fmt.Errorf("upload failed with status: %d", resp.StatusCode)
	}

	duration := time.Since(startTime).Seconds()
	speed := float64(fileSize) / duration / (1024 * 1024)
	log.Printf("Upload complete [%s]: %d bytes in %.1fs (%.1f MB/s)", requestID, fileSize, duration, speed)

	// Update metrics
	uploadsTotal.WithLabelValues("success").Inc()
	uploadDuration.Observe(duration)
	uploadBytesTotal.Add(float64(fileSize))
	uploadSpeed.Observe(speed)

	// S3 will automatically send event notification to server
	log.Printf("File uploaded to S3 [%s], waiting for S3 event notification", requestID)

	return nil
}

func (c *Client) Close() {
	if c.nc != nil {
		c.nc.Close()
	}
}

func main() {
	natsURL := flag.String("nats", "nats://localhost:4222", "NATS server URL")
	tenantID := flag.String("tenant", "tenant-1", "Tenant ID")
	clientID := flag.String("id", "client-001", "Client ID")
	metricsPort := flag.String("metrics-port", "9090", "Metrics server port")
	flag.Parse()

	if *tenantID == "" || *clientID == "" {
		log.Fatal("Both -tenant and -id flags are required")
	}

	client, err := NewClient(*natsURL, *tenantID, *clientID, *metricsPort)
	if err != nil {
		log.Fatalf("Failed to create client: %v", err)
	}
	defer client.Close()

	log.Printf("Client ready. S3 will send event notifications to server after uploads.")

	// Wait for interrupt signal
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	<-sigChan

	log.Println("Shutting down client...")
	log.Println("Client stopped")
}

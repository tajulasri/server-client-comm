package main

import (
	"encoding/json"
	"testing"
	"time"
)

func TestMessageSerialization(t *testing.T) {
	// Test heartbeat message
	msg := Message{
		Type: "heartbeat",
		Payload: map[string]string{
			"tenant": "tenant-1",
			"client": "client-001",
		},
	}

	data, err := json.Marshal(msg)
	if err != nil {
		t.Fatalf("Failed to marshal message: %v", err)
	}

	var decoded Message
	err = json.Unmarshal(data, &decoded)
	if err != nil {
		t.Fatalf("Failed to unmarshal message: %v", err)
	}

	if decoded.Type != "heartbeat" {
		t.Errorf("Expected type 'heartbeat', got '%s'", decoded.Type)
	}
}

func TestFileUploadRequestSerialization(t *testing.T) {
	req := FileUploadRequest{
		FilePath:  "/test/path/file.txt",
		UploadURL: "https://s3.amazonaws.com/bucket/key",
		S3Key:     "tenant/client/file.txt",
	}

	data, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("Failed to marshal request: %v", err)
	}

	var decoded FileUploadRequest
	err = json.Unmarshal(data, &decoded)
	if err != nil {
		t.Fatalf("Failed to unmarshal request: %v", err)
	}

	if decoded.FilePath != req.FilePath {
		t.Errorf("Expected FilePath '%s', got '%s'", req.FilePath, decoded.FilePath)
	}
	if decoded.UploadURL != req.UploadURL {
		t.Errorf("Expected UploadURL '%s', got '%s'", req.UploadURL, decoded.UploadURL)
	}
	if decoded.S3Key != req.S3Key {
		t.Errorf("Expected S3Key '%s', got '%s'", req.S3Key, decoded.S3Key)
	}
}

func TestClientInfoTracking(t *testing.T) {
	s := &Server{
		clients: make(map[string]ClientInfo),
	}

	// Add a client
	key := "tenant-1:client-001"
	s.clients[key] = ClientInfo{
		TenantID: "tenant-1",
		ClientID: "client-001",
		LastSeen: time.Now(),
		Status:   "online",
	}

	// Verify client exists
	client, exists := s.clients[key]
	if !exists {
		t.Error("Client should exist in map")
	}

	if client.TenantID != "tenant-1" {
		t.Errorf("Expected tenant 'tenant-1', got '%s'", client.TenantID)
	}

	if client.Status != "online" {
		t.Errorf("Expected status 'online', got '%s'", client.Status)
	}
}

func TestUploadRequestCreation(t *testing.T) {
	s := &Server{
		uploadRequests: make(map[string]*UploadRequest),
	}

	requestID := "test-request-123"
	uploadReq := &UploadRequest{
		RequestID: requestID,
		TenantID:  "tenant-1",
		ClientID:  "client-001",
		FilePath:  "/test/file.txt",
		S3Key:     "tenant-1/client-001/file.txt",
		Status:    "pending",
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}

	s.uploadRequests[requestID] = uploadReq

	// Verify request exists
	req, exists := s.uploadRequests[requestID]
	if !exists {
		t.Error("Upload request should exist")
	}

	if req.Status != "pending" {
		t.Errorf("Expected status 'pending', got '%s'", req.Status)
	}

	if req.TenantID != "tenant-1" {
		t.Errorf("Expected tenant 'tenant-1', got '%s'", req.TenantID)
	}
}

func TestStaleClientDetection(t *testing.T) {
	s := &Server{
		clients: make(map[string]ClientInfo),
	}

	// Add a stale client (last seen > 90 seconds ago)
	key := "tenant-1:stale-client"
	s.clients[key] = ClientInfo{
		TenantID: "tenant-1",
		ClientID: "stale-client",
		LastSeen: time.Now().Add(-120 * time.Second), // 2 minutes ago
		Status:   "online",
	}

	// Check if client is stale
	client := s.clients[key]
	if time.Since(client.LastSeen) > ClientTimeout {
		// Client should be considered stale
		delete(s.clients, key)
	}

	// Verify client was removed
	if _, exists := s.clients[key]; exists {
		t.Error("Stale client should have been removed")
	}
}

package main

import (
	"encoding/json"
	"testing"
)

func TestMessageTypes(t *testing.T) {
	// Test heartbeat message
	msg := Message{
		Type: "heartbeat",
		Payload: map[string]string{
			"tenant": "tenant-1",
			"client": "client-001",
			"status": "online",
		},
	}

	if msg.Type != "heartbeat" {
		t.Errorf("Expected type 'heartbeat', got '%s'", msg.Type)
	}
}

func TestFileUploadRequestDeserialization(t *testing.T) {
	jsonData := `{
		"file_path": "/home/user/test.txt",
		"upload_url": "https://s3.amazonaws.com/bucket/key",
		"s3_key": "tenant/client/test.txt"
	}`

	var req FileUploadRequest
	err := json.Unmarshal([]byte(jsonData), &req)
	if err != nil {
		t.Fatalf("Failed to unmarshal: %v", err)
	}

	if req.FilePath != "/home/user/test.txt" {
		t.Errorf("Expected FilePath '/home/user/test.txt', got '%s'", req.FilePath)
	}

	if req.S3Key != "tenant/client/test.txt" {
		t.Errorf("Expected S3Key 'tenant/client/test.txt', got '%s'", req.S3Key)
	}
}

func TestHeartbeatMessageCreation(t *testing.T) {
	tenantID := "tenant-1"
	clientID := "client-001"

	msg := Message{
		Type: "heartbeat",
		Payload: map[string]string{
			"tenant": tenantID,
			"client": clientID,
			"status": "online",
		},
	}

	data, err := json.Marshal(msg)
	if err != nil {
		t.Fatalf("Failed to marshal heartbeat: %v", err)
	}

	// Unmarshal and verify
	var decoded Message
	err = json.Unmarshal(data, &decoded)
	if err != nil {
		t.Fatalf("Failed to unmarshal heartbeat: %v", err)
	}

	if decoded.Type != "heartbeat" {
		t.Errorf("Expected type 'heartbeat', got '%s'", decoded.Type)
	}

	payload, ok := decoded.Payload.(map[string]interface{})
	if !ok {
		t.Fatal("Payload is not a map")
	}

	if payload["tenant"] != tenantID {
		t.Errorf("Expected tenant '%s', got '%s'", tenantID, payload["tenant"])
	}
}

func TestUploadStatusMessage(t *testing.T) {
	requestID := "test-123"
	statusMsg := Message{
		Type:      "upload_status",
		RequestID: requestID,
		Payload: map[string]interface{}{
			"tenant": "tenant-1",
			"client": "client-001",
			"status": "failed",
			"error":  "file not found",
		},
	}

	if statusMsg.RequestID != requestID {
		t.Errorf("Expected RequestID '%s', got '%s'", requestID, statusMsg.RequestID)
	}

	if statusMsg.Type != "upload_status" {
		t.Errorf("Expected type 'upload_status', got '%s'", statusMsg.Type)
	}
}

# Error Handling & Timeout Configuration

## Overview

This document explains how the file transfer system handles errors and timeouts during large file uploads.

## Timeout Configuration

### Client-Side Timeout
- **HTTP Upload Timeout**: 120 minutes (2 hours)
- Location: `client/client.go:398`
- Allows for very large file uploads over slow connections

### Server-Side Timeout
- **Upload Request Timeout**: 120 minutes (2 hours)
- Location: `server/main.go:386`
- Server marks uploads as failed if file not found in S3 after 120 minutes

## Error Handling Mechanisms

### 1. Client-to-Server Error Reporting

When a client encounters an error during upload, it reports back to the server via NATS.

**Flow:**
```
Client Upload Error
    ↓
Client publishes to: filetransfer.upload.status.{tenant}.{client}
    ↓
Server receives error notification
    ↓
Server updates UploadRequest with error message and status="failed"
```

**Error Types Reported:**
- File not found on client
- File read errors
- Network errors during S3 upload
- HTTP errors from S3
- Permission denied

### 2. Server Monitoring

The server continuously monitors upload progress:

**Polling Mechanism:**
- Checks S3 every 5 seconds for pending uploads
- Location: `server/main.go:353`
- Uses S3 HeadObject API to verify file existence

**Timeout Logic:**
```go
if time.Since(req.CreatedAt) > 120*time.Minute {
    req.Status = "failed"
    req.ErrorMessage = "Upload timeout: file not found in S3 after 120 minutes"
}
```

## Error Message Storage

All errors are stored in the `UploadRequest` struct:

```json
{
  "request_id": "uuid",
  "tenant_id": "tenant-1",
  "client_id": "restaurant-001",
  "status": "failed",
  "error_message": "file not found: open /path/to/file: no such file or directory",
  "created_at": "2025-10-15T14:30:00Z",
  "updated_at": "2025-10-15T14:35:00Z"
}
```

## Viewing Errors

### Via CLI

```bash
# Check specific upload
go run cli/cli.go status -id <request-id>

# Output includes error message
Upload Request Status
================================================================================
Request ID: b29dd7be-afba-4f19-b12b-ee93c733cd08
Tenant:     tenant-1
Client:     restaurant-001
File Path:  /home/appuser/file_to_download.txt
S3 Key:     tenant-1/restaurant-001/1760541116/file_to_download.txt
Status:     failed
Error:      file not found: open /home/appuser/file_to_download.txt: no such file or directory
Created:    2025-10-15T14:30:00Z
Updated:    2025-10-15T14:30:05Z
```

### Via REST API

```bash
# Get upload status
curl http://localhost:8080/api/upload/status/<request-id>

# Response includes error_message field
{
  "request_id": "uuid",
  "status": "failed",
  "error_message": "file not found: ..."
}
```

## Error Scenarios

### Scenario 1: File Not Found on Client

```
1. Server sends upload request to client
2. Client tries to open file: /home/appuser/missing.txt
3. Client gets error: "file not found"
4. Client publishes error to NATS
5. Server receives error and updates request:
   - Status: "failed"
   - ErrorMessage: "file not found: open /home/appuser/missing.txt: no such file or directory"
```

### Scenario 2: Network Error During Upload

```
1. Client starts uploading 10GB file
2. After 5GB, network connection drops
3. HTTP client returns error: "connection reset"
4. Client publishes error to NATS
5. Server marks upload as failed with error message
```

### Scenario 3: Upload Timeout

```
1. Server sends upload request at 10:00 AM
2. Client never responds (crashed/offline)
3. Server polls S3 every 5 seconds
4. At 12:00 PM (120 minutes later):
   - Server marks upload as failed
   - ErrorMessage: "Upload timeout: file not found in S3 after 120 minutes"
```

### Scenario 4: S3 Returns HTTP Error

```
1. Client uploads file to S3
2. S3 returns HTTP 500 (Internal Server Error)
3. Client detects status code != 200/204
4. Client reports error to server
5. Server updates:
   - Status: "failed"
   - ErrorMessage: "upload failed with status: 500"
```

## Monitoring

### Prometheus Metrics

**Client Metrics:**
```
filetransfer_client_uploads_total{status="file_not_found"}
filetransfer_client_uploads_total{status="upload_error"}
filetransfer_client_uploads_total{status="http_error"}
filetransfer_client_uploads_total{status="success"}
```

**Server Metrics:**
```
filetransfer_uploads_total{tenant="tenant-1",client="restaurant-001",status="client_error"}
filetransfer_uploads_total{tenant="tenant-1",client="restaurant-001",status="timeout"}
filetransfer_uploads_total{tenant="tenant-1",client="restaurant-001",status="success"}
```

### Log Messages

**Client Logs:**
```
2025/10/15 14:30:05 Failed to upload file [request-id]: file not found: ...
2025/10/15 14:30:05 Reported upload error to server [request-id]
```

**Server Logs:**
```
2025/10/15 14:30:05 Upload failed (client-reported) [request-id]: tenant-1/restaurant-001 - file not found: ...
2025/10/15 14:30:05 Upload timeout [request-id]: tenant-1/restaurant-001
```

## Configuration

### Adjusting Timeouts

**Client HTTP Timeout:**
```go
// client/client.go
client := &http.Client{
    Timeout: 120 * time.Minute, // Change this value
}
```

**Server Timeout:**
```go
// server/main.go
if time.Since(req.CreatedAt) > 120*time.Minute { // Change this value
    // ... timeout logic
}
```

**Recommendations:**
- For large files (> 10GB): 180-240 minutes
- For normal files (< 1GB): 30-60 minutes
- For small files (< 100MB): 15-30 minutes

### Polling Interval

Current: 5 seconds (server/main.go:353)

```go
ticker := time.NewTicker(5 * time.Second) // Adjust polling frequency
```

**Trade-offs:**
- Faster polling (1-2s): More responsive, higher S3 API costs
- Slower polling (10-30s): Lower costs, slower status updates

## Best Practices

1. **Always check error messages** in upload status responses
2. **Set appropriate timeouts** based on expected file sizes
3. **Monitor Prometheus metrics** for error trends
4. **Use request IDs** to trace upload lifecycle in logs
5. **Implement retry logic** in your upload workflow for transient errors

## Troubleshooting

### Upload stuck in "pending" status

**Possible causes:**
1. Client crashed or offline
2. File doesn't exist on client
3. Network issues between client and S3
4. S3 endpoint unreachable

**Solution:**
```bash
# Check client logs
docker logs client-tenant1-restaurant001

# Check if file exists
docker exec client-tenant1-restaurant001 ls -lh /home/appuser/file_to_download.txt

# Test S3 connectivity
docker exec client-tenant1-restaurant001 curl -I http://localstack:4566
```

### Upload showing "failed" with timeout error

**Possible causes:**
1. Upload taking longer than 120 minutes
2. Client never received the upload request
3. NATS connectivity issues

**Solution:**
```bash
# Increase timeout in both client and server
# Check NATS connectivity
docker logs nats-server

# Verify client is receiving messages
docker logs client-tenant1-restaurant001 | grep "File upload request received"
```

### Upload showing "failed" with client error

**Possible causes:**
1. File permissions issue
2. Disk space full
3. S3 credentials invalid

**Solution:**
```bash
# Check the specific error message in the status response
go run cli/cli.go status -id <request-id>

# Look for "Error:" field with detailed message
```

## Future Enhancements

1. **Retry mechanism**: Automatically retry failed uploads
2. **Progress reporting**: Client reports upload progress percentage
3. **Resumable uploads**: Support resuming interrupted uploads
4. **File validation**: Checksum verification after upload
5. **Alert integration**: Send alerts for repeated failures

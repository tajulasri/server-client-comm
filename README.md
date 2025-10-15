# File Transfer System with NATS

A distributed file transfer system using NATS for messaging, S3 for storage, and multi-tenant client support.

## Architecture

- **Server**: Manages clients, generates pre-signed S3 URLs, monitors uploads
- **Clients**: Connect via NATS, upload files to S3 when requested
- **NATS**: Message broker for client-server communication
- **S3 (LocalStack)**: Object storage for uploaded files
- **CLI**: Command-line interface for managing uploads and monitoring status

## Components

```
├── server/          # Server application
├── client/          # Client application
├── cli/             # CLI tool
├── docker-compose.yml
├── create-test-files.sh    # Create test files in clients
└── test-upload-all.sh      # Test uploads from all clients
```

## Quick Start

### 1. Start Infrastructure

```bash
# Start all services (NATS, LocalStack, Server, Clients)
docker compose up -d

# Check service status
docker compose ps
```

### 2. Create Test Files

```bash
# Create 100MB test files in all client containers
./create-test-files.sh 100

# Or create smaller files (5MB default)
./create-test-files.sh 5
```

### 3. Test File Uploads

```bash
# Trigger upload from all clients
./test-upload-all.sh

# Or upload from specific client
go run cli/cli.go download \
  -tenant tenant-1 \
  -client restaurant-001 \
  -file /home/appuser/file_to_download.txt \
  -dest ./downloads/file.txt
```

### 4. Monitor Upload Status

```bash
# Check all upload requests
go run cli/cli.go status

# Check specific upload by request ID
go run cli/cli.go status -id <request-id>

# List connected clients
go run cli/cli.go list

# Monitor S3 bucket contents (see what's uploaded behind the scenes)
aws --endpoint-url=http://localhost:4566 s3 ls s3://file-transfers --recursive
```

## CLI Usage

### Commands

```bash
# Show help
go run cli/cli.go help

# List all connected clients
go run cli/cli.go list

# List clients for specific tenant
go run cli/cli.go list -tenant tenant-1

# Request file upload from client
go run cli/cli.go download \
  -tenant <tenant-id> \
  -client <client-id> \
  -file <remote-path> \
  -dest <local-path>

# Check all upload request statuses
go run cli/cli.go status

# Check specific upload request
go run cli/cli.go status -id <request-id>
```

### CLI Options

**List Command:**
- `-server <url>` - Server URL (default: http://localhost:8080)
- `-tenant <id>` - Filter by tenant ID (optional)

**Download Command:**
- `-server <url>` - Server URL (default: http://localhost:8080)
- `-tenant <id>` - Tenant ID (required)
- `-client <id>` - Client ID (required)
- `-file <path>` - Remote file path on client (required)
- `-dest <path>` - Local destination path (required)

**Status Command:**
- `-server <url>` - Server URL (default: http://localhost:8080)
- `-id <request-id>` - Request ID (optional - shows all if omitted)

## REST API

### Base URL
```
http://localhost:8080
```

### Endpoints

#### 1. Health Check
```bash
GET /health

# Example
curl http://localhost:8080/health
```

**Response:**
```json
{
  "status": "healthy",
  "nats": true,
  "clients": 4,
  "timestamp": 1234567890
}
```

#### 2. List Connected Clients
```bash
GET /api/clients

# Example
curl http://localhost:8080/api/clients
```

**Response:**
```json
{
  "clients": [
    {
      "tenant_id": "tenant-1",
      "client_id": "restaurant-001",
      "last_seen": "2025-10-15T14:30:00Z",
      "status": "online"
    }
  ],
  "count": 4
}
```

#### 3. Request File Upload
```bash
POST /api/upload/request
Content-Type: application/json

# Example
curl -X POST http://localhost:8080/api/upload/request \
  -H "Content-Type: application/json" \
  -d '{
    "tenant_id": "tenant-1",
    "client_id": "restaurant-001",
    "file_path": "/home/appuser/file_to_download.txt"
  }'
```

**Request Body:**
```json
{
  "tenant_id": "tenant-1",
  "client_id": "restaurant-001",
  "file_path": "/home/appuser/file_to_download.txt"
}
```

**Response:**
```json
{
  "request_id": "b29dd7be-afba-4f19-b12b-ee93c733cd08",
  "status": "request sent"
}
```

#### 4. Get Upload Status
```bash
GET /api/upload/status/:request_id

# Example
curl http://localhost:8080/api/upload/status/b29dd7be-afba-4f19-b12b-ee93c733cd08
```

**Response:**
```json
{
  "request_id": "b29dd7be-afba-4f19-b12b-ee93c733cd08",
  "tenant_id": "tenant-1",
  "client_id": "restaurant-001",
  "file_path": "/home/appuser/file_to_download.txt",
  "s3_key": "tenant-1/restaurant-001/1760541116/file_to_download.txt",
  "status": "completed",
  "created_at": "2025-10-15T14:30:00Z",
  "updated_at": "2025-10-15T14:30:05Z",
  "file_size": 5242880
}
```

**Status Values:**
- `pending` - Upload requested, waiting for client
- `completed` - File successfully uploaded to S3
- `failed` - Upload failed or timed out

#### 5. List All Upload Requests
```bash
GET /api/upload/requests

# Example
curl http://localhost:8080/api/upload/requests
```

**Response:**
```json
{
  "requests": [
    {
      "request_id": "b29dd7be-afba-4f19-b12b-ee93c733cd08",
      "tenant_id": "tenant-1",
      "client_id": "restaurant-001",
      "file_path": "/home/appuser/file_to_download.txt",
      "s3_key": "tenant-1/restaurant-001/1760541116/file_to_download.txt",
      "status": "completed",
      "created_at": "2025-10-15T14:30:00Z",
      "updated_at": "2025-10-15T14:30:05Z",
      "file_size": 5242880
    }
  ],
  "count": 1
}
```

#### 6. Prometheus Metrics
```bash
GET /metrics

# Example
curl http://localhost:8080/metrics
```

## Configuration

### Default Clients

The system starts with 4 pre-configured clients:

| Tenant ID | Client ID | Metrics Port |
|-----------|-----------|--------------|
| tenant-1 | restaurant-001 | 9090 |
| tenant-1 | restaurant-002 | 9092 |
| tenant-2 | store-001 | 9093 |
| tenant-2 | store-002 | 9094 |

### Server Configuration

Environment variables and flags:
- `NATS_URL` - NATS server URL (default: nats://localhost:4222)
- `S3_ENDPOINT` - S3 endpoint (default: http://localhost:4566)
- `S3_REGION` - S3 region (default: us-east-1)
- `S3_BUCKET` - S3 bucket name (default: file-transfers)
- `HTTP_PORT` - HTTP server port (default: 8080)

### Client Configuration

Each client requires:
- `NATS_URL` - NATS server URL
- `TENANT_ID` - Tenant identifier
- `CLIENT_ID` - Client identifier
- `METRICS_PORT` - Prometheus metrics port

## Monitoring

### Prometheus Metrics

**Server Metrics** (http://localhost:8080/metrics):
- `filetransfer_connected_clients_total` - Number of connected clients per tenant
- `filetransfer_uploads_total` - Total upload requests by status
- `filetransfer_upload_duration_seconds` - Upload duration histogram
- `filetransfer_upload_bytes_total` - Total bytes uploaded

**Client Metrics** (http://localhost:9090/metrics, etc.):
- `filetransfer_client_nats_connected` - NATS connection status
- `filetransfer_client_heartbeats_sent_total` - Total heartbeats sent
- `filetransfer_client_uploads_total` - Total uploads by status
- `filetransfer_client_upload_speed_mbps` - Upload speed distribution

### Health Checks

```bash
# Server health
curl http://localhost:8080/health

# Client health (example for restaurant-001)
curl http://localhost:9090/health
```

## Development

### Build

```bash
# Build server
cd server
go build -o server

# Build client
cd client
go build -o client

# Build CLI
cd cli
go build -o cli
```

### Run Locally

```bash
# Start NATS
docker run -p 4222:4222 nats:2.10-alpine -js

# Start LocalStack
docker run -p 4566:4566 localstack/localstack

# Start server
cd server
go run main.go

# Start client
cd client
go run client.go -tenant tenant-1 -id restaurant-001
```

## Troubleshooting

### Clients showing as Offline

Check that:
1. NATS server is running: `docker compose ps nats`
2. Server is receiving heartbeats: `docker compose logs server | grep heartbeat`
3. Client heartbeat interval is correct (30s)

### Upload requests stuck in "pending"

Check that:
1. Client received the upload request: `docker compose logs <client-name>`
2. File exists on client: `docker exec <client-name> ls -lh /home/appuser/file_to_download.txt`
3. LocalStack is running: `docker compose ps localstack`
4. S3 bucket exists: `aws --endpoint-url=http://localhost:4566 s3 ls`

### View logs

```bash
# All services
docker compose logs -f

# Specific service
docker compose logs -f server
docker compose logs -f client-tenant1-restaurant001

# NATS messages
docker compose logs -f nats
```

## Testing

### Integration Test Flow

1. Start services: `docker compose up -d`
2. Create test files: `./create-test-files.sh 100`
3. Trigger uploads: `./test-upload-all.sh`
4. Monitor status: `go run cli/cli.go status`
5. Verify in S3: `aws --endpoint-url=http://localhost:4566 s3 ls s3://file-transfers --recursive`

### Cleanup

```bash
# Stop all services
docker compose down

# Remove volumes
docker compose down -v

# Clean uploaded files
rm -rf downloads/
```

## License

MIT

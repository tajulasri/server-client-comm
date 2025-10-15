#!/bin/bash
# LocalStack S3 Event Notification Setup Script
# This configures S3 to send notifications to server webhook when files are uploaded

set -e

BUCKET_NAME="file-transfers"
SERVER_WEBHOOK="http://server:8080/api/webhook/s3-event"
AWS_ENDPOINT="http://localstack:4566"

echo "Setting up S3 event notifications for bucket: $BUCKET_NAME"

# Wait for LocalStack to be ready
echo "Waiting for LocalStack..."
until aws --endpoint-url=$AWS_ENDPOINT s3 ls 2>/dev/null; do
  echo "LocalStack not ready yet, waiting..."
  sleep 2
done

echo "LocalStack is ready!"

# Create bucket if it doesn't exist
echo "Creating bucket $BUCKET_NAME..."
aws --endpoint-url=$AWS_ENDPOINT s3 mb s3://$BUCKET_NAME 2>/dev/null || echo "Bucket already exists"

# Configure S3 event notification
echo "Configuring S3 event notifications..."

# LocalStack supports webhook notifications directly
# Create notification configuration
cat > /tmp/notification-config.json <<EOF
{
  "LambdaFunctionConfigurations": [],
  "TopicConfigurations": [],
  "QueueConfigurations": [],
  "EventBridgeConfiguration": {},
  "CloudFunctionConfiguration": {
    "CloudFunction": "$SERVER_WEBHOOK",
    "Events": ["s3:ObjectCreated:*"]
  }
}
EOF

# Note: LocalStack Community Edition has limited notification support
# For full S3 event notification simulation, you can use:
# 1. LocalStack Pro (paid)
# 2. Manual webhook simulation (what we're doing with POST /api/webhook/s3-event)
# 3. AWS EventBridge in production

echo "✓ S3 bucket configured"
echo "✓ For testing, manually POST to $SERVER_WEBHOOK after uploads"
echo ""
echo "Example test:"
echo "  curl -X POST http://localhost:8080/api/webhook/s3-event \\"
echo "    -H 'Content-Type: application/json' \\"
echo "    -d '{\"request_id\":\"test-123\", \"tenant_id\":\"tenant-1\", \"client_id\":\"client-001\", \"s3_key\":\"tenant-1/client-001/123/test.txt\", \"bucket\":\"file-transfers\", \"file_size\":1024, \"status\":\"success\"}'"

# List bucket contents
echo ""
echo "Bucket contents:"
aws --endpoint-url=$AWS_ENDPOINT s3 ls s3://$BUCKET_NAME/ --recursive || echo "Bucket is empty"

echo ""
echo "Setup complete!"

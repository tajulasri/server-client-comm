#!/bin/bash

# Test file upload from all clients
# This script will trigger file upload requests for all connected clients

echo "Testing file upload from all clients..."
echo ""

# File path on client containers
FILE_PATH="/home/appuser/file_to_download.txt"

# Array of clients (tenant-id, client-id)
declare -a CLIENTS=(
    "tenant-1:restaurant-001"
    "tenant-1:restaurant-002"
    "tenant-2:store-001"
    "tenant-2:store-002"
)

# Loop through each client and trigger upload
for CLIENT_INFO in "${CLIENTS[@]}"; do
    IFS=':' read -r TENANT CLIENT <<< "$CLIENT_INFO"

    echo "=================================================="
    echo "Triggering upload for: $TENANT / $CLIENT"
    echo "=================================================="

    go run cli/cli.go download \
        -tenant "$TENANT" \
        -client "$CLIENT" \
        -file "$FILE_PATH" \
        -dest "./downloads/${TENANT}_${CLIENT}_file.txt"

    echo ""
    sleep 1
done

echo "=================================================="
echo "All upload requests sent!"
echo "=================================================="
echo ""
echo "Check status with:"
echo "  go run cli/cli.go status"
echo ""
echo "Or check specific request:"
echo "  go run cli/cli.go status -id <request-id>"

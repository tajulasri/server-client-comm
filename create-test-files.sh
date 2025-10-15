#!/bin/bash

# Create test files in all client containers
# Usage: ./create-test-files.sh [size_in_mb]
# Default size: 5MB

SIZE_MB=${1:-5}

echo "Creating ${SIZE_MB}MB test files in all client containers..."
echo ""

# Array of client container names
CLIENTS=(
    "client-tenant1-restaurant001"
    "client-tenant1-restaurant002"
    "client-tenant2-store001"
    "client-tenant2-store002"
)

# Create test file in each client
for CLIENT in "${CLIENTS[@]}"; do
    echo "Creating test file in $CLIENT..."
    docker exec "$CLIENT" sh -c "dd if=/dev/urandom of=/home/appuser/file_to_download.txt bs=1M count=$SIZE_MB 2>&1 && ls -lh /home/appuser/file_to_download.txt"

    if [ $? -eq 0 ]; then
        echo "✓ Success: $CLIENT"
    else
        echo "✗ Failed: $CLIENT"
    fi
    echo ""
done

echo "Test file creation complete!"

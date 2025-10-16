package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"text/tabwriter"
	"time"
)

const (
	DefaultServerURL = "http://localhost:8080"
)

type ClientInfo struct {
	TenantID  string    `json:"tenant_id"`
	ClientID  string    `json:"client_id"`
	LastSeen  time.Time `json:"last_seen"`
	Status    string    `json:"status"`
}

type ClientsResponse struct {
	Clients []ClientInfo `json:"clients"`
	Count   int          `json:"count"`
}

type DownloadRequest struct {
	TenantID string `json:"tenant_id"`
	ClientID string `json:"client_id"`
	FilePath string `json:"file_path"`
	DestPath string `json:"dest_path"`
}

type DownloadResponse struct {
	Status  string `json:"status"`
	Message string `json:"message"`
	Tenant  string `json:"tenant"`
	Client  string `json:"client"`
	File    string `json:"file"`
	Dest    string `json:"dest"`
	Error   string `json:"error"`
}

type UploadRequest struct {
	RequestID    string    `json:"request_id"`
	TenantID     string    `json:"tenant_id"`
	ClientID     string    `json:"client_id"`
	FilePath     string    `json:"file_path"`
	S3Key        string    `json:"s3_key"`
	Status       string    `json:"status"`
	ErrorMessage string    `json:"error_message,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
	FileSize     int64     `json:"file_size,omitempty"`
}

type UploadRequestsResponse struct {
	Requests []*UploadRequest `json:"requests"`
	Count    int              `json:"count"`
}

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	command := os.Args[1]

	switch command {
	case "list":
		listCommand()
	case "download":
		downloadCommand()
	case "status":
		statusCommand()
	case "help", "-h", "--help":
		printUsage()
	default:
		fmt.Printf("Unknown command: %s\n\n", command)
		printUsage()
		os.Exit(1)
	}
}

func listCommand() {
	fs := flag.NewFlagSet("list", flag.ExitOnError)
	serverURL := fs.String("server", DefaultServerURL, "Server URL")
	tenant := fs.String("tenant", "", "Filter by tenant ID (optional)")
	fs.Parse(os.Args[2:])

	url := *serverURL + "/api/clients"
	if *tenant != "" {
		url += "?tenant_id=" + *tenant
	}

	resp, err := http.Get(url)
	if err != nil {
		fmt.Printf("Error: Failed to connect to server: %v\n", err)
		os.Exit(1)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		fmt.Printf("Error: Server returned status %d: %s\n", resp.StatusCode, string(body))
		os.Exit(1)
	}

	var clientsResp ClientsResponse
	if err := json.NewDecoder(resp.Body).Decode(&clientsResp); err != nil {
		fmt.Printf("Error: Failed to parse response: %v\n", err)
		os.Exit(1)
	}

	if len(clientsResp.Clients) == 0 {
		if *tenant != "" {
			fmt.Printf("No clients found for tenant: %s\n", *tenant)
		} else {
			fmt.Println("No clients connected")
		}
		return
	}

	// Group clients by tenant
	tenantMap := make(map[string][]ClientInfo)
	for _, client := range clientsResp.Clients {
		tenantMap[client.TenantID] = append(tenantMap[client.TenantID], client)
	}

	// Print header
	fmt.Printf("\nConnected Clients (%d total)\n", clientsResp.Count)
	fmt.Println(repeatChar("=", 80))

	// Print clients grouped by tenant
	for tenantID, clients := range tenantMap {
		fmt.Printf("\nTenant: %s (%d clients)\n", tenantID, len(clients))
		fmt.Println(repeatChar("-", 80))

		w := tabwriter.NewWriter(os.Stdout, 0, 0, 3, ' ', 0)
		fmt.Fprintln(w, "STATUS\tCLIENT ID\tLAST SEEN\t")
		fmt.Fprintln(w, "------\t---------\t---------\t")

		for _, client := range clients {
			status := "Online"
			if client.Status != "online" {
				status = "Offline"
			}

			lastSeen := formatTimeSince(client.LastSeen)
			fmt.Fprintf(w, "%s\t%s\t%s\t\n", status, client.ClientID, lastSeen)
		}

		w.Flush()
	}

	fmt.Println()
}

func downloadCommand() {
	fs := flag.NewFlagSet("download", flag.ExitOnError)
	serverURL := fs.String("server", DefaultServerURL, "Server URL")
	tenant := fs.String("tenant", "", "Tenant ID (required)")
	client := fs.String("client", "", "Client ID (required)")
	file := fs.String("file", "", "Remote file path (required)")
	dest := fs.String("dest", "", "Local destination path (required)")
	fs.Parse(os.Args[2:])

	// Validate required flags
	if *tenant == "" || *client == "" || *file == "" || *dest == "" {
		fmt.Println("Error: All flags are required for download command")
		fmt.Println()
		fmt.Println("Usage:")
		fmt.Println("  cli download -tenant <tenant-id> -client <client-id> -file <remote-path> -dest <local-path>")
		fmt.Println()
		fmt.Println("Example:")
		fmt.Println("  cli download -tenant tenant-1 -client restaurant-001 -file $HOME/file_to_download.txt -dest ./downloads/file.txt")
		os.Exit(1)
	}

	// Create download request
	reqBody := DownloadRequest{
		TenantID: *tenant,
		ClientID: *client,
		FilePath: *file,
		DestPath: *dest,
	}

	jsonData, _ := json.Marshal(reqBody)

	fmt.Printf("Requesting file download...\n")
	fmt.Printf("  Tenant: %s\n", *tenant)
	fmt.Printf("  Client: %s\n", *client)
	fmt.Printf("  File:   %s\n", *file)
	fmt.Printf("  Dest:   %s\n", *dest)
	fmt.Println()

	// Send upload request to server (server will ask client to upload to S3)
	resp, err := http.Post(*serverURL+"/api/upload/request", "application/json", bytes.NewBuffer(jsonData))
	if err != nil {
		fmt.Printf("Error: Failed to connect to server: %v\n", err)
		os.Exit(1)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)

	// Parse the response which contains request_id and status
	var uploadResp struct {
		RequestID string `json:"request_id"`
		Status    string `json:"status"`
		Error     string `json:"error"`
	}
	if err := json.Unmarshal(body, &uploadResp); err != nil {
		fmt.Printf("Error: Failed to parse response: %v\n", err)
		fmt.Printf("Response: %s\n", string(body))
		os.Exit(1)
	}

	if resp.StatusCode != http.StatusOK {
		fmt.Printf("Error: %s\n", uploadResp.Error)
		os.Exit(1)
	}

	fmt.Printf("Success: Upload request sent\n")
	fmt.Printf("Request ID: %s\n", uploadResp.RequestID)
	fmt.Printf("Status: %s\n", uploadResp.Status)
	fmt.Printf("\nNote: The file will be uploaded from the client to S3.\n")
	fmt.Printf("Check status with: cli status -id %s\n", uploadResp.RequestID)
}

func statusCommand() {
	fs := flag.NewFlagSet("status", flag.ExitOnError)
	serverURL := fs.String("server", DefaultServerURL, "Server URL")
	requestID := fs.String("id", "", "Request ID (optional - shows specific request)")
	fs.Parse(os.Args[2:])

	// If request ID provided, show specific request
	if *requestID != "" {
		url := fmt.Sprintf("%s/api/upload/status/%s", *serverURL, *requestID)
		resp, err := http.Get(url)
		if err != nil {
			fmt.Printf("Error: Failed to connect to server: %v\n", err)
			os.Exit(1)
		}
		defer resp.Body.Close()

		body, _ := io.ReadAll(resp.Body)

		if resp.StatusCode == http.StatusNotFound {
			fmt.Printf("Error: Upload request not found: %s\n", *requestID)
			os.Exit(1)
		}

		if resp.StatusCode != http.StatusOK {
			fmt.Printf("Error: Server returned status %d: %s\n", resp.StatusCode, string(body))
			os.Exit(1)
		}

		var uploadReq UploadRequest
		if err := json.Unmarshal(body, &uploadReq); err != nil {
			fmt.Printf("Error: Failed to parse response: %v\n", err)
			os.Exit(1)
		}

		fmt.Printf("\nUpload Request Status\n")
		fmt.Println(repeatChar("=", 80))
		fmt.Printf("Request ID: %s\n", uploadReq.RequestID)
		fmt.Printf("Tenant:     %s\n", uploadReq.TenantID)
		fmt.Printf("Client:     %s\n", uploadReq.ClientID)
		fmt.Printf("File Path:  %s\n", uploadReq.FilePath)
		fmt.Printf("S3 Key:     %s\n", uploadReq.S3Key)
		fmt.Printf("Status:     %s\n", uploadReq.Status)
		if uploadReq.ErrorMessage != "" {
			fmt.Printf("Error:      %s\n", uploadReq.ErrorMessage)
		}
		fmt.Printf("Created:    %s\n", uploadReq.CreatedAt.Format(time.RFC3339))
		fmt.Printf("Updated:    %s\n", uploadReq.UpdatedAt.Format(time.RFC3339))
		if uploadReq.FileSize > 0 {
			fmt.Printf("File Size:  %d bytes\n", uploadReq.FileSize)
		}
		fmt.Println()
		return
	}

	// Otherwise, list all requests
	url := *serverURL + "/api/upload/requests"
	resp, err := http.Get(url)
	if err != nil {
		fmt.Printf("Error: Failed to connect to server: %v\n", err)
		os.Exit(1)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		fmt.Printf("Error: Server returned status %d: %s\n", resp.StatusCode, string(body))
		os.Exit(1)
	}

	var requestsResp UploadRequestsResponse
	if err := json.NewDecoder(resp.Body).Decode(&requestsResp); err != nil {
		fmt.Printf("Error: Failed to parse response: %v\n", err)
		os.Exit(1)
	}

	if len(requestsResp.Requests) == 0 {
		fmt.Println("No upload requests found")
		return
	}

	fmt.Printf("\nUpload Requests (%d total)\n", requestsResp.Count)
	fmt.Println(repeatChar("=", 80))

	// Print table
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 3, ' ', 0)
	fmt.Fprintln(w, "REQUEST ID\tTENANT\tCLIENT\tSTATUS\tFILE SIZE\tCREATED\t")
	fmt.Fprintln(w, "----------\t------\t------\t------\t---------\t-------\t")

	for _, req := range requestsResp.Requests {
		fileSize := "-"
		if req.FileSize > 0 {
			fileSize = fmt.Sprintf("%d B", req.FileSize)
		}

		createdAgo := formatTimeSince(req.CreatedAt)

		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t\n",
			req.RequestID, req.TenantID, req.ClientID, req.Status, fileSize, createdAgo)
	}

	w.Flush()

	// Print error messages for failed uploads
	hasErrors := false
	for _, req := range requestsResp.Requests {
		if req.ErrorMessage != "" {
			hasErrors = true
			break
		}
	}

	if hasErrors {
		fmt.Println()
		fmt.Println("Errors:")
		fmt.Println(repeatChar("-", 80))
		for _, req := range requestsResp.Requests {
			if req.ErrorMessage != "" {
				// Truncate request ID for display
				shortID := req.RequestID
				if len(shortID) > 13 {
					shortID = shortID[:13] + "..."
				}
				fmt.Printf("[%s] %s/%s: %s\n", shortID, req.TenantID, req.ClientID, req.ErrorMessage)
			}
		}
	}

	fmt.Println()
}

func printUsage() {
	fmt.Println("File Transfer CLI - NATS-based file transfer system")
	fmt.Println()
	fmt.Println("Usage:")
	fmt.Println("  cli <command> [options]")
	fmt.Println()
	fmt.Println("Commands:")
	fmt.Println("  list                List connected clients")
	fmt.Println("  download            Download a file from a client")
	fmt.Println("  status              Check upload request status")
	fmt.Println("  help                Show this help message")
	fmt.Println()
	fmt.Println("List Options:")
	fmt.Println("  -server <url>       Server URL (default: http://localhost:8080)")
	fmt.Println("  -tenant <id>        Filter by tenant ID (optional)")
	fmt.Println()
	fmt.Println("Download Options:")
	fmt.Println("  -server <url>       Server URL (default: http://localhost:8080)")
	fmt.Println("  -tenant <id>        Tenant ID (required)")
	fmt.Println("  -client <id>        Client ID (required)")
	fmt.Println("  -file <path>        Remote file path (required)")
	fmt.Println("  -dest <path>        Local destination path (required)")
	fmt.Println()
	fmt.Println("Status Options:")
	fmt.Println("  -server <url>       Server URL (default: http://localhost:8080)")
	fmt.Println("  -id <request-id>    Request ID (optional - shows all if omitted)")
	fmt.Println()
	fmt.Println("Examples:")
	fmt.Println("  # List all connected clients")
	fmt.Println("  cli list")
	fmt.Println()
	fmt.Println("  # List clients for a specific tenant")
	fmt.Println("  cli list -tenant tenant-1")
	fmt.Println()
	fmt.Println("  # Download a file")
	fmt.Println("  cli download \\")
	fmt.Println("    -tenant tenant-1 \\")
	fmt.Println("    -client restaurant-001 \\")
	fmt.Println("    -file /home/appuser/file_to_download.txt \\")
	fmt.Println("    -dest ./downloads/file.txt")
	fmt.Println()
	fmt.Println("  # Check status of all upload requests")
	fmt.Println("  cli status")
	fmt.Println()
	fmt.Println("  # Check status of a specific upload request")
	fmt.Println("  cli status -id <request-id>")
}

func formatTimeSince(t time.Time) string {
	duration := time.Since(t)

	if duration < time.Minute {
		return fmt.Sprintf("%d seconds ago", int(duration.Seconds()))
	} else if duration < time.Hour {
		return fmt.Sprintf("%d minutes ago", int(duration.Minutes()))
	} else if duration < 24*time.Hour {
		return fmt.Sprintf("%d hours ago", int(duration.Hours()))
	} else {
		return fmt.Sprintf("%d days ago", int(duration.Hours()/24))
	}
}

func repeatChar(char string, count int) string {
	result := ""
	for i := 0; i < count; i++ {
		result += char
	}
	return result
}

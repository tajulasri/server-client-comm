package main

import (
	"testing"
	"time"
)

func TestFormatTimeSince(t *testing.T) {
	now := time.Now()

	// Test seconds
	result := formatTimeSince(now.Add(-30 * time.Second))
	if result != "30 seconds ago" {
		t.Errorf("Expected '30 seconds ago', got '%s'", result)
	}

	// Test minutes
	result = formatTimeSince(now.Add(-5 * time.Minute))
	if result != "5 minutes ago" {
		t.Errorf("Expected '5 minutes ago', got '%s'", result)
	}

	// Test hours
	result = formatTimeSince(now.Add(-3 * time.Hour))
	if result != "3 hours ago" {
		t.Errorf("Expected '3 hours ago', got '%s'", result)
	}

	// Test days
	result = formatTimeSince(now.Add(-48 * time.Hour))
	if result != "2 days ago" {
		t.Errorf("Expected '2 days ago', got '%s'", result)
	}
}

func TestRepeatChar(t *testing.T) {
	// Test normal case
	result := repeatChar("=", 5)
	if result != "=====" {
		t.Errorf("Expected '=====', got '%s'", result)
	}

	// Test with different char
	result = repeatChar("-", 3)
	if result != "---" {
		t.Errorf("Expected '---', got '%s'", result)
	}

	// Test with zero
	result = repeatChar("*", 0)
	if result != "" {
		t.Errorf("Expected empty string, got '%s'", result)
	}

	// Test with single char
	result = repeatChar("X", 1)
	if result != "X" {
		t.Errorf("Expected 'X', got '%s'", result)
	}
}

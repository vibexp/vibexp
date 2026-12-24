package testutils

import (
	"testing"
)

func TestCreatePromptRequest(t *testing.T) {
	// Test with default values
	req := CreatePromptRequest()
	if req.Name != "Test Prompt" {
		t.Errorf("Expected Name 'Test Prompt', got %s", req.Name)
	}
	if req.Slug != "test-prompt" {
		t.Errorf("Expected Slug 'test-prompt', got %s", req.Slug)
	}
	if req.Status != "draft" {
		t.Errorf("Expected Status 'draft', got %s", req.Status)
	}

	// Test with overrides
	customName := "Custom Prompt Name"
	customSlug := "custom-slug"
	req = CreatePromptRequest(
		WithPromptName(customName),
		WithPromptSlug(customSlug),
		WithPromptStatus("published"),
	)

	if req.Name != customName {
		t.Errorf("Expected Name '%s', got %s", customName, req.Name)
	}
	if req.Slug != customSlug {
		t.Errorf("Expected Slug '%s', got %s", customSlug, req.Slug)
	}
	if req.Status != "published" {
		t.Errorf("Expected Status 'published', got %s", req.Status)
	}
}

func TestUpdatePromptRequest(t *testing.T) {
	req := UpdatePromptRequest()

	if req.Name == nil || *req.Name != "Updated Test Prompt" {
		t.Error("Expected Name to be 'Updated Test Prompt'")
	}
	if req.Status == nil || *req.Status != "published" {
		t.Error("Expected Status to be 'published'")
	}

	// Test with overrides
	customName := "Custom Updated Name"
	req = UpdatePromptRequest(
		WithUpdatePromptName(customName),
	)

	if req.Name == nil || *req.Name != customName {
		t.Errorf("Expected Name '%s', got %v", customName, req.Name)
	}
}

func TestCreateAPIKeyRequest(t *testing.T) {
	keyName := "Test Key"
	req := CreateAPIKeyRequest(keyName)

	if req.Name != keyName {
		t.Errorf("Expected Name '%s', got %s", keyName, req.Name)
	}
}

func TestRenderPromptRequest(t *testing.T) {
	req := RenderPromptRequest()
	if req.Placeholders == nil {
		t.Error("Expected Placeholders to not be nil")
	}
	if req.Placeholders["context"] != "This is test context" {
		t.Error("Expected default context placeholder")
	}
	if req.Placeholders["name"] != "Test User" {
		t.Error("Expected default name placeholder")
	}

	// Test with custom placeholders
	customPlaceholders := map[string]string{
		"custom": "custom value",
		"test":   "test value",
	}

	req = RenderPromptRequest(
		WithRenderPromptPlaceholders(customPlaceholders),
	)

	if req.Placeholders["custom"] != "custom value" {
		t.Error("Expected custom placeholder to be set")
	}
	if req.Placeholders["test"] != "test value" {
		t.Error("Expected test placeholder to be set")
	}
}

// SPDX-License-Identifier: AGPL-3.0-or-later

package ai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
)

// TestResult is what a provider check found.
type TestResult struct {
	OK     bool     `json:"ok"`
	Detail string   `json:"detail"`
	Models []string `json:"models,omitempty"`
}

// TestProvider makes one free request (Anthropic's model list) to see
// whether a key works. Nothing is billed.
func TestProvider(ctx context.Context, hc *http.Client, provider, baseURL, key string) TestResult {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	switch provider {
	case "anthropic":
		if key == "" {
			return TestResult{Detail: "No key"}
		}
		c := anthropicClient(key, baseURL)
		page, err := c.Models.List(ctx, anthropic.ModelListParams{})
		if err != nil {
			return TestResult{Detail: shortErr(err)}
		}
		r := TestResult{OK: true}
		for _, m := range page.Data {
			r.Models = append(r.Models, m.ID)
		}
		r.Detail = fmt.Sprintf("The key works · %d models", len(r.Models))
		return r
	}
	return TestResult{Detail: "This provider cannot be tested yet"}
}

// shortErr keeps an error readable in the admin page, and never echoes a key.
func shortErr(err error) string {
	var ae *anthropic.Error
	if errors.As(err, &ae) {
		switch ae.StatusCode {
		case http.StatusUnauthorized:
			return "The key was refused"
		case http.StatusForbidden:
			return "The key has no access"
		}
		return fmt.Sprintf("Anthropic answered HTTP %d", ae.StatusCode)
	}
	switch {
	case strings.Contains(err.Error(), "HTTP 401"):
		return "The key was refused"
	case errors.Is(err, context.DeadlineExceeded):
		return "No answer within 20 seconds"
	case strings.Contains(err.Error(), "connection refused"), strings.Contains(err.Error(), "no such host"):
		return "Not reachable"
	}
	s := err.Error()
	if len(s) > 120 {
		s = strings.ToValidUTF8(s[:120], "")
	}
	return s
}

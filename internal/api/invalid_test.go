// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"phon/internal/store"
)

func TestInvalid(t *testing.T) {
	var ae apiError
	if err := invalid(errors.New("unknown theme \"x\"")); !errors.As(err, &ae) || ae.status != http.StatusBadRequest {
		t.Fatalf("validation: %v", err)
	}
	if err := invalid(fmt.Errorf("put: %w", store.ErrNotFound)); errors.As(err, &ae) {
		t.Fatalf("not found must stay a 404: %v", err)
	}
	if err := invalid(fmt.Errorf("x: %w", errors.ErrUnsupported)); !errors.As(err, &ae) {
		t.Fatal("plain errors are refusals")
	}
}

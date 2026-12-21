// SPDX-License-Identifier: AGPL-3.0-or-later

package ai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"phon/internal/store"
)

// A worker with a token: Phon's probe sends it; a mismatch shows as offline
// with a clear reason instead of every job failing with 401.
func TestWorkerToken(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		if got != "Bearer right" {
			w.Write([]byte(`{"ok":true,"busy":false,"auth":"required"}`))
			return
		}
		w.Write([]byte(`{"ok":true,"busy":false}`))
	}))
	defer srv.Close()
	defer func(v string) { store.WorkerToken = v }(store.WorkerToken)

	w := &Workers{}
	store.WorkerToken = "wrong"
	st := w.probe(context.Background(), WorkerParakeet, srv.URL+"/v1")
	if st.Status != WorkerOffline || st.Error == "" || got != "Bearer wrong" {
		t.Fatalf("mismatch: %+v (sent %q)", st, got)
	}
	store.WorkerToken = "right"
	if st := w.probe(context.Background(), WorkerParakeet, srv.URL+"/v1"); st.Status != WorkerOnline {
		t.Fatalf("match: %+v", st)
	}
	c, err := (&store.Store{}).ResolveAI(0, "transcribe")
	if err == nil && c.Key != "right" {
		t.Fatalf("transcribe choice carries key %q", c.Key)
	}
}

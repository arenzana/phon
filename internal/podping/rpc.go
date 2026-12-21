// SPDX-License-Identifier: AGPL-3.0-or-later

package podping

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"phon/internal/ua"
	"strconv"
	"strings"
	"time"
)

const (
	maxResponseBytes = 64 << 20        // a full 100-block batch is about 1 MB today
	maxRetryAfter    = 5 * time.Minute // longest we let a node tell us to stay away
)

// node is one API endpoint and its health.
type node struct {
	url       string
	fails     int       // consecutive failures
	notBefore time.Time // backing off until then
	lastReq   time.Time // for request spacing
}

// pool sends JSON-RPC calls to one node at a time, spacing requests, backing
// off from nodes that fail and moving on to the next one.
type pool struct {
	l     *Listener
	nodes []*node
	cur   int // index of the preferred node; sticky while it works
}

func newPool(l *Listener) *pool {
	p := &pool{l: l}
	for _, u := range l.Nodes {
		p.nodes = append(p.nodes, &node{url: strings.TrimSpace(u)})
	}
	return p
}

// pick returns the node to use next: the current one unless it is backing
// off, otherwise the first later node that is not, otherwise whichever comes
// out of backoff soonest.
func (p *pool) pick(now time.Time) *node {
	best := -1
	for i := range p.nodes {
		j := (p.cur + i) % len(p.nodes)
		n := p.nodes[j]
		if !n.notBefore.After(now) {
			best = j
			break
		}
		if best < 0 || n.notBefore.Before(p.nodes[best].notBefore) {
			best = j
		}
	}
	p.cur = best
	return p.nodes[best]
}

// fail records a failure of n and moves the preference to the next node.
// retryAfter, if positive, is the server's own request to stay away.
func (p *pool) fail(n *node, err error, retryAfter time.Duration) {
	n.fails++
	d := backoff(n.fails, p.l.backoffBase, p.l.backoffMax)
	if retryAfter > d {
		d = min(retryAfter, maxRetryAfter)
	}
	n.notBefore = time.Now().Add(d)
	for i, m := range p.nodes {
		if m == n && i == p.cur {
			p.cur = (i + 1) % len(p.nodes)
		}
	}
	p.l.Log.Debug("podping: node failed", "node", n.url, "err", err, "fails", n.fails, "retry_in", d.Round(time.Millisecond))
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string { return fmt.Sprintf("rpc error %d: %s", e.Code, e.Message) }

// httpError is a non-200 response.
type httpError struct {
	status     int
	retryAfter time.Duration
}

func (e *httpError) Error() string { return "http status " + strconv.Itoa(e.status) }

// call makes one JSON-RPC request to the picked node, waiting first for that
// node's backoff and request spacing. On failure the node is penalised and
// the error returned; the caller just calls again and gets the next node.
func (p *pool) call(ctx context.Context, method string, params, result any) (*node, error) {
	n := p.pick(time.Now())
	ready := n.lastReq.Add(p.l.minInterval)
	if n.notBefore.After(ready) {
		ready = n.notBefore
	}
	if err := sleep(ctx, time.Until(ready)); err != nil {
		return n, err
	}
	n.lastReq = time.Now()

	err := p.do(ctx, n.url, method, params, result)
	if err == nil {
		n.fails = 0
		return n, nil
	}
	if ctx.Err() != nil {
		return n, ctx.Err() // our own cancellation, not the node's fault
	}
	var he *httpError
	var ra time.Duration
	if errors.As(err, &he) {
		ra = he.retryAfter
	}
	p.fail(n, err, ra)
	p.l.Log.Warn("podping: request failed", "node", n.url, "method", method, "err", err)
	return n, err
}

func (p *pool) do(ctx context.Context, url, method string, params, result any) error {
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", ua.String())
	resp, err := p.l.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return &httpError{status: resp.StatusCode, retryAfter: retryAfter(resp.Header.Get("Retry-After"), time.Now())}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return err
	}
	if len(data) > maxResponseBytes {
		return errors.New("response too large")
	}
	var env struct {
		Result json.RawMessage `json:"result"`
		Error  *rpcError       `json:"error"`
	}
	if err := json.Unmarshal(data, &env); err != nil {
		return fmt.Errorf("decoding response: %w", err)
	}
	if env.Error != nil {
		return env.Error
	}
	if len(env.Result) == 0 {
		return errors.New("response has no result")
	}
	if err := json.Unmarshal(env.Result, result); err != nil {
		return fmt.Errorf("decoding result: %w", err)
	}
	return nil
}

// retryAfter parses a Retry-After header: seconds or an HTTP date.
func retryAfter(v string, now time.Time) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if s, err := strconv.Atoi(v); err == nil {
		return max(time.Duration(s)*time.Second, 0)
	}
	if t, err := http.ParseTime(v); err == nil {
		return max(t.Sub(now), 0)
	}
	return 0
}

// head returns the current head block number.
func (p *pool) head(ctx context.Context) (int64, error) {
	var r struct {
		Head int64 `json:"head_block_number"`
	}
	n, err := p.call(ctx, "condenser_api.get_dynamic_global_properties", []any{}, &r)
	if err != nil {
		return 0, err
	}
	if r.Head <= 0 {
		err := errors.New("no head block number")
		p.fail(n, err, 0)
		return 0, err
	}
	return r.Head, nil
}

// blocks returns up to count consecutive blocks starting at from. Fewer, or
// none, come back when the range reaches past the head.
func (p *pool) blocks(ctx context.Context, from int64, count int) (*node, []block, error) {
	var r struct {
		Blocks []block `json:"blocks"`
	}
	n, err := p.call(ctx, "block_api.get_block_range",
		map[string]any{"starting_block_num": from, "count": count}, &r)
	return n, r.Blocks, err
}

// following returns the accounts that account follows.
func (p *pool) following(ctx context.Context, account string) (map[string]bool, error) {
	var r []struct {
		Following string `json:"following"`
	}
	if _, err := p.call(ctx, "condenser_api.get_following", []any{account, "", "blog", 1000}, &r); err != nil {
		return nil, err
	}
	m := make(map[string]bool, len(r))
	for _, f := range r {
		if f.Following != "" {
			m[f.Following] = true
		}
	}
	return m, nil
}

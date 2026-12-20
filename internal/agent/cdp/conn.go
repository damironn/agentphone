// Package cdp is a minimal Chrome DevTools Protocol client over a single
// WebSocket connection.
//
// One root connection speaks to the browser; flattened sessions (attached page
// targets) multiplex over it. Commands are keyed by (sessionId, id) so several
// pages can be driven from one socket.
package cdp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

// ErrClosed is returned once the connection is gone.
var ErrClosed = errors.New("cdp: connection closed")

type pendingKey struct {
	session string
	id      int64
}

type rawMessage struct {
	ID        int64           `json:"id,omitempty"`
	Method    string          `json:"method,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *RPCError       `json:"error,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
}

// RPCError is an error returned by the browser for one command.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    string `json:"data,omitempty"`
}

func (e *RPCError) Error() string {
	if e.Data != "" {
		return fmt.Sprintf("cdp: %s (%d): %s", e.Message, e.Code, e.Data)
	}
	return fmt.Sprintf("cdp: %s (%d)", e.Message, e.Code)
}

// transport is the shared websocket plus the pending-command registry.
type transport struct {
	ws      *websocket.Conn
	writeMu sync.Mutex
	mu      sync.Mutex
	pending map[pendingKey]chan rawMessage
	nextID  int64
	closed  atomic.Bool
	done    chan struct{}
	once    sync.Once
}

func newTransport(ws *websocket.Conn) *transport {
	t := &transport{
		ws:      ws,
		pending: make(map[pendingKey]chan rawMessage),
		done:    make(chan struct{}),
	}
	go t.readLoop()
	return t
}

func (t *transport) close() error {
	var err error
	t.once.Do(func() {
		t.closed.Store(true)
		close(t.done)
		err = t.ws.Close()
		t.mu.Lock()
		for k, ch := range t.pending {
			close(ch)
			delete(t.pending, k)
		}
		t.mu.Unlock()
	})
	return err
}

func (t *transport) call(ctx context.Context, session, method string, params any, out any) error {
	if t.closed.Load() {
		return ErrClosed
	}
	id := atomic.AddInt64(&t.nextID, 1)

	var raw json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return fmt.Errorf("cdp %s: encode params: %w", method, err)
		}
		raw = b
	}

	key := pendingKey{session: session, id: id}
	ch := make(chan rawMessage, 1)
	t.mu.Lock()
	t.pending[key] = ch
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		delete(t.pending, key)
		t.mu.Unlock()
	}()

	if err := t.write(rawMessage{ID: id, Method: method, Params: raw, SessionID: session}); err != nil {
		return err
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.done:
		return ErrClosed
	case msg, ok := <-ch:
		if !ok {
			return ErrClosed
		}
		if msg.Error != nil {
			return msg.Error
		}
		if out != nil && len(msg.Result) > 0 {
			if err := json.Unmarshal(msg.Result, out); err != nil {
				return fmt.Errorf("cdp %s: decode result: %w", method, err)
			}
		}
		return nil
	}
}

func (t *transport) write(m rawMessage) error {
	b, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("cdp write: encode: %w", err)
	}
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	if err := t.ws.SetWriteDeadline(time.Now().Add(30 * time.Second)); err != nil {
		return err
	}
	return t.ws.WriteMessage(websocket.TextMessage, b)
}

func (t *transport) readLoop() {
	defer func() {
		// close() may already have fired (Close before the socket died);
		// only the first transition closes done.
		t.once.Do(func() {
			t.closed.Store(true)
			close(t.done)
		})
	}()
	for {
		_, data, err := t.ws.ReadMessage()
		if err != nil {
			return
		}
		var msg rawMessage
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		if msg.ID == 0 {
			continue // event frame
		}
		t.mu.Lock()
		ch, ok := t.pending[pendingKey{session: msg.SessionID, id: msg.ID}]
		t.mu.Unlock()
		if ok {
			ch <- msg
		}
	}
}

// Conn is a CDP scope: either the browser root or one attached page session.
type Conn struct {
	tr      *transport
	session string // empty for the browser root
	isRoot  bool
}

// Dial connects to a browser-level or page-level CDP websocket URL.
func Dial(ctx context.Context, wsURL string) (*Conn, error) {
	wsURL, err := NormalizeWS(wsURL)
	if err != nil {
		return nil, err
	}
	dialer := *websocket.DefaultDialer
	dialer.HandshakeTimeout = 30 * time.Second
	ws, resp, dialErr := dialer.DialContext(ctx, wsURL, nil)
	if dialErr != nil {
		if resp != nil {
			return nil, fmt.Errorf("cdp dial: %w (http %d)", dialErr, resp.StatusCode)
		}
		return nil, fmt.Errorf("cdp dial: %w", dialErr)
	}
	ws.SetReadLimit(64 << 20)
	return &Conn{tr: newTransport(ws), isRoot: true}, nil
}

// Session derives a flattened session handle sharing the socket.
func (c *Conn) Session(sessionID string) *Conn {
	return &Conn{tr: c.tr, session: sessionID}
}

// Close tears down the socket (sessions share it, so this closes all).
func (c *Conn) Close() error { return c.tr.close() }

// Detach drops this session and leaves the socket open.
func (c *Conn) Detach(ctx context.Context) error {
	if c.isRoot || c.session == "" {
		return nil
	}
	return c.tr.call(ctx, "", "Target.detachFromTarget", map[string]any{"sessionId": c.session}, nil)
}

// Call issues one CDP command and decodes the result into out (may be nil).
func (c *Conn) Call(ctx context.Context, method string, params any, out any) error {
	return c.tr.call(ctx, c.session, method, params, out)
}

// IsClosed reports whether the socket is gone.
func (c *Conn) IsClosed() bool { return c.tr.closed.Load() }

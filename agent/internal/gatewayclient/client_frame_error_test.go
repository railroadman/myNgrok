package gatewayclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestClientRejectsUnexpectedBinaryFrameTypeWithReadableError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		_, _, _ = conn.Read(r.Context())
		hello, _ := json.Marshal(envelope{Type: "server_hello", Payload: serverHello{ProtocolVersion: protocolVersion, SessionID: "ses_test"}})
		_ = conn.Write(r.Context(), websocket.MessageText, hello)
		frame, _ := (binaryFrame{Type: responseBodyChunk, RequestID: "req_1", Payload: []byte("x")}).marshalBinary()
		_ = conn.Write(r.Context(), websocket.MessageBinary, frame)
		_, _, _ = conn.Read(r.Context())
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := New().Connect(ctx, Config{GatewayURL: "ws" + strings.TrimPrefix(server.URL, "http"), Token: "tkn_test", Version: "test"}, nil)
	if err == nil || !strings.Contains(err.Error(), "unexpected binary frame type 2") || strings.Contains(err.Error(), "%!w") {
		t.Fatalf("error = %v", err)
	}
}

func TestClientRejectsBinaryChunkForUnknownRequest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		_, _, _ = conn.Read(r.Context())
		hello, _ := json.Marshal(envelope{Type: "server_hello", Payload: serverHello{ProtocolVersion: protocolVersion, SessionID: "ses_test"}})
		_ = conn.Write(r.Context(), websocket.MessageText, hello)
		frame, _ := (binaryFrame{Type: requestBodyChunk, RequestID: "req_missing", Payload: []byte("x")}).marshalBinary()
		_ = conn.Write(r.Context(), websocket.MessageBinary, frame)
		_, _, _ = conn.Read(r.Context())
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := New().Connect(ctx, Config{GatewayURL: "ws" + strings.TrimPrefix(server.URL, "http"), Token: "tkn_test", Version: "test"}, nil)
	if err == nil || !strings.Contains(err.Error(), "unknown request") {
		t.Fatalf("error = %v", err)
	}
}

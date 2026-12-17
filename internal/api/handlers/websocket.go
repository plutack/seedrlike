package handlers

import (
	"bufio"
	"fmt"
	"log/slog"
	"net"
	"net/http"

	"github.com/gorilla/websocket"
	ws "github.com/plutack/seedrlike/internal/core/websocket"
)

// Gorilla's default origin check permits only same-host browser connections.
var upgrader = websocket.Upgrader{}

// Gorilla expects a direct Hijacker; Laravel exposes it through Unwrap.
type upgradeWriter struct{ http.ResponseWriter }

func (w upgradeWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return http.NewResponseController(w.ResponseWriter).Hijack()
}

func UpgradeRequest(wm *ws.WebsocketManager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Upgrade HTTP request to WebSocket connection
		conn, err := upgrader.Upgrade(upgradeWriter{w}, r, nil)
		if err != nil {
			slog.Error("WebSocket upgrade failed", "operation", "websocket_upgrade", "reason", "upgrade_failed", "error_type", fmt.Sprintf("%T", err))
			return
		}

		slog.Debug("WebSocket connected", "operation", "websocket_connect")
		userID, _ := r.Context().Value(UserIDKey).(string)
		var userIDPtr *string
		if userID != "" {
			userIDPtr = &userID
		}
		wm.RegisterClient(conn, userIDPtr)
		defer wm.UnregisterClient(conn)

		// Read control frames so closed sockets release their handler and registration.
		conn.SetReadLimit(1024)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}
}

package ws

import (
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// ProgressBroadcastInterval is the single cadence at which download, zip, and
// upload progress updates are broadcast, so every phase ticks at the same rate.
const ProgressBroadcastInterval = 2 * time.Second

type TorrentUpdate struct {
	Type     string  `json:"type"`
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Status   string  `json:"status"`
	Progress float64 `json:"progress"`
	Speed    string  `json:"speed"`
	ETA      string  `json:"eta"`
	// TotalSize and BytesCompleted describe the current phase (download/zip/
	// upload) in bytes, for an "X of Y" display. 0 when unknown.
	TotalSize      int64   `json:"total_size"`
	BytesCompleted int64   `json:"bytes_completed"`
	UserID         *string `json:"-"`
	CanCancel      bool    `json:"can_cancel,omitempty"`
}

type RefreshUpdate struct {
	Type    string `json:"type"`
	Message string `json:"message "`
}

func (u TorrentUpdate) Stringify() string {
	return fmt.Sprintf("ID: %s\nName: %s\nStatus: %s\n", u.ID, u.Name, u.Status)
}

func (u RefreshUpdate) Stringify() string {
	return fmt.Sprintf("Type: %s\nMessage: %s\n", u.Type, u.Message)
}

type Update interface {
	Stringify() string
}

type Client struct {
	Conn   *websocket.Conn
	UserID *string
}

type WebsocketManager struct {
	clients         map[*websocket.Conn]*string
	broadcast       chan Update
	register        chan Client
	unregister      chan *websocket.Conn
	progressData    map[string]float64
	activeDownloads map[string]TorrentUpdate // add other info here?
	mu              sync.Mutex
}

func New() *WebsocketManager {
	return &WebsocketManager{
		clients:         make(map[*websocket.Conn]*string),
		broadcast:       make(chan Update, 256),
		register:        make(chan (Client)),
		unregister:      make(chan (*websocket.Conn)),
		progressData:    make(map[string]float64),
		activeDownloads: make(map[string]TorrentUpdate),
	}

}

func (wm *WebsocketManager) Run() {
	for {
		select {
		case client := <-wm.register:
			wm.clients[client.Conn] = client.UserID
			wm.mu.Lock()
			updates := make([]TorrentUpdate, 0, len(wm.activeDownloads))
			for _, update := range wm.activeDownloads {
				updates = append(updates, update)
			}
			wm.mu.Unlock()
			for _, update := range updates {
				// Filter: Public (UserID nil) OR Owned by user
				if update.UserID == nil || (client.UserID != nil && *update.UserID == *client.UserID) {
					_ = client.Conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
					err := client.Conn.WriteJSON(update)
					if err != nil {
						slog.Debug("websocket_write_failed", "operation", "initial_snapshot", "error_type", fmt.Sprintf("%T", err))
						client.Conn.Close()
						delete(wm.clients, client.Conn)
					}
				}
			}

		case c := <-wm.unregister:
			if _, ok := wm.clients[c]; ok {
				delete(wm.clients, c)
				c.Close()
			}

		case message := <-wm.broadcast:
			for conn, userID := range wm.clients {
				allowed := true
				if update, ok := message.(TorrentUpdate); ok {
					if update.UserID != nil {
						if userID == nil || *userID != *update.UserID {
							allowed = false
						}
					}
				}

				if allowed {
					_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
					err := conn.WriteJSON(message)
					if err != nil {
						slog.Debug("websocket_write_failed", "operation", "broadcast", "error_type", fmt.Sprintf("%T", err))
						conn.Close()
						delete(wm.clients, conn)
					}
				}
			}
		}
	}
}

func (wm *WebsocketManager) SendProgress(u Update) {
	wm.mu.Lock()
	switch v := u.(type) {
	case TorrentUpdate:
		if v.Status == "started" || v.Status == "downloading" || v.Status == "pending" || v.Status == "uploading" || v.Status == "zipping" {
			wm.activeDownloads[v.ID] = v
		}
		if v.Status == "completed" || v.Status == "failed" || v.Status == "stopped" {
			delete(wm.activeDownloads, v.ID)
		}
	case RefreshUpdate:
	}

	wm.mu.Unlock()
	// Progress is a live snapshot, not durable work. A slow browser must never
	// block downloads or uploads. Reconnection receives activeDownloads.
	select {
	case wm.broadcast <- u:
	default:
	}

}

func (wm *WebsocketManager) RegisterClient(c *websocket.Conn, userID *string) {
	wm.register <- Client{Conn: c, UserID: userID}
}

func (wm *WebsocketManager) UnregisterClient(c *websocket.Conn) {
	wm.unregister <- c
}

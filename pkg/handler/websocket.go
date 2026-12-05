package handler

import (
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/jusoaresg/gorgon/config"
	"github.com/labstack/echo/v4"
)

const wsWriteTimeout = 5 * time.Second

var upgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
	CheckOrigin: func(r *http.Request) bool {
		return true
	},
}

var clients = make(map[*websocket.Conn]bool)
var mutex = &sync.Mutex{}
var sendMu = &sync.Mutex{}

func WebSocketHandler(c echo.Context) error {
	logger := config.GetLogger().WithGroup("websocket").With("name", "WebSocketHandler")
	conn, err := upgrader.Upgrade(c.Response().Writer, c.Request(), nil)
	if err != nil {
		//TODO: Logger message
		logger.Error("webSocket upgrade failed", slog.String("error", err.Error()))
		return err
	}

	mutex.Lock()
	clients[conn] = true
	mutex.Unlock()

	defer func() {
		mutex.Lock()
		delete(clients, conn)
		mutex.Unlock()
		conn.Close()
	}()

	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			break
		}
	}

	return nil
}

func SendWebSocketMessage(message any) {
	logger := config.GetLogger().WithGroup("websocket").With("name", "SendWebSocketMessage")

	sendMu.Lock()
	defer sendMu.Unlock()

	mutex.Lock()
	snapshot := make([]*websocket.Conn, 0, len(clients))
	for client := range clients {
		snapshot = append(snapshot, client)
	}
	mutex.Unlock()

	var failed []*websocket.Conn
	for _, client := range snapshot {
		_ = client.SetWriteDeadline(time.Now().Add(wsWriteTimeout))
		if err := client.WriteJSON(message); err != nil {
			logger.Error("error while sending websocket message",
				slog.Any("Message", message),
				slog.Any("Client", client),
				slog.String("error", err.Error()),
			)
			client.Close()
			failed = append(failed, client)
		}
	}

	if len(failed) > 0 {
		mutex.Lock()
		for _, client := range failed {
			delete(clients, client)
		}
		mutex.Unlock()
	}
}

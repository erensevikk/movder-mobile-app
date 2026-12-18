package controllers

import (
	"github.com/gorilla/websocket"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func chatPair(t *testing.T) (*chatConn, *websocket.Conn) {
	t.Helper()
	sockets := make(chan *websocket.Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var u websocket.Upgrader
		socket, err := u.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		sockets <- socket
	}))
	t.Cleanup(server.Close)
	peer, _, err := websocket.DefaultDialer.Dial("ws"+server.URL[4:], nil)
	if err != nil {
		t.Fatal(err)
	}
	conn := &chatConn{Conn: <-sockets}
	t.Cleanup(func() { conn.Close(); peer.Close() })
	return conn, peer
}

func TestConcurrentChatBroadcasts(t *testing.T) {
	conn, peer := chatPair(t)
	joinRoom(t.Name(), "u", conn)
	defer leaveRoom(t.Name(), "u", conn)
	var wg sync.WaitGroup
	for _, kind := range []string{"message", "read_receipt"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				broadcastToRoom(t.Name(), ChatMessage{Type: kind})
			}
		}()
	}
	peer.SetReadDeadline(time.Now().Add(5 * time.Second))
	counts := map[string]int{}
	for range 200 {
		var msg ChatMessage
		if err := peer.ReadJSON(&msg); err != nil {
			t.Fatal(err)
		}
		counts[msg.Type]++
	}
	wg.Wait()
	if counts["message"] != 100 || counts["read_receipt"] != 100 {
		t.Fatal(counts)
	}
}

package controllers

import (
	"github.com/gorilla/websocket"
	"testing"
	"time"
)

func TestUnmatchUsesStoredRoom(t *testing.T) {
	const id = "657baabac89c49235c823e6a"
	a, pa := chatPair(t)
	b, pb := chatPair(t)
	joinRoom(id, "a", a)
	joinRoom(id, "b", b)
	defer leaveRoom(id, "a", a)
	defer leaveRoom(id, "b", b)
	for _, sender := range []string{"b", "a"} {
		event, key := unmatchEvent(id, sender)
		if key != "chatroom:"+id {
			t.Fatal(key)
		}
		broadcastToRoom(event.RoomID, event)
		for _, peer := range []*websocket.Conn{pa, pb} {
			peer.SetReadDeadline(time.Now().Add(2 * time.Second))
			var got ChatMessage
			if err := peer.ReadJSON(&got); err != nil || got.Type != "unmatch" || got.RoomID != id || got.SenderID != sender {
				t.Fatal(err, got)
			}
		}
	}
	if event, key := unmatchEvent("", "a"); event.RoomID != "" || key != "" {
		t.Fatal(event, key)
	}
}

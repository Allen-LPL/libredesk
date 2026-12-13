package ws

import (
	"encoding/json"
	"fmt"
	"sync"
	"testing"

	"github.com/abhinavxd/libredesk/internal/ws/models"
	"github.com/zerodha/logf"
)

func TestBroadcastTo200ConcurrentEscrowRooms(t *testing.T) {
	lo := logf.New(logf.Opts{})
	hub := NewHub(&lo, nil)

	const rooms = 200
	const membersPerRoom = 3
	clients := make([]*Client, 0, rooms*membersPerRoom)
	roomMembers := make([][]int, rooms)

	uid := 1000
	for r := 0; r < rooms; r++ {
		ids := make([]int, 0, membersPerRoom)
		for m := 0; m < membersPerRoom; m++ {
			uid++
			c := &Client{
				ID:   uid,
				Hub:  hub,
				Send: make(chan models.WSMessage, 16),
			}
			hub.AddClient(c)
			clients = append(clients, c)
			ids = append(ids, uid)
		}
		roomMembers[r] = ids
	}

	var wg sync.WaitGroup
	for r := 0; r < rooms; r++ {
		wg.Add(1)
		go func(roomIdx int) {
			defer wg.Done()
			convUUID := fmt.Sprintf("escrow-room-%03d", roomIdx)
			delivered := hub.BroadcastToRoom(convUUID, roomMembers[roomIdx], models.Event{
				Type:             models.MessageTypeEscrowCard,
				ConversationUUID: convUUID,
				Data:             map[string]any{"room": roomIdx},
			})
			if delivered != membersPerRoom {
				t.Errorf("room %d: expected %d deliveries, got %d", roomIdx, membersPerRoom, delivered)
			}
		}(r)
	}
	wg.Wait()

	received := 0
	for _, c := range clients {
		select {
		case raw := <-c.Send:
			var evt models.Event
			if err := json.Unmarshal(raw.Data, &evt); err != nil {
				t.Fatalf("client %d invalid JSON: %v", c.ID, err)
			}
			if evt.Type != models.MessageTypeEscrowCard {
				t.Fatalf("unexpected msg type: %s", evt.Type)
			}
			received++
		default:
			t.Fatalf("client %d did not receive room fan-out", c.ID)
		}
	}
	if received != rooms*membersPerRoom {
		t.Fatalf("expected %d deliveries, got %d", rooms*membersPerRoom, received)
	}
}

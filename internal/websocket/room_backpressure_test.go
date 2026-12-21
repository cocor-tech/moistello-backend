package websocket

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/moistello/backend/pkg/metrics"
)

// dialTestClientWithHeartbeat upgrades a real WebSocket connection against hub
// with custom heartbeat timings so timeout tests run quickly and deterministically
// without mutating package-level defaults.
func dialTestClientWithHeartbeat(
	t *testing.T,
	hub *Hub,
	userID string,
	pingInterval time.Duration,
	pongTimeout time.Duration,
	maxMissed int32,
) (*websocket.Conn, func()) {
	t.Helper()
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		client := NewClient(hub, conn, userID)
		client.pingPeriod = pingInterval
		client.pongWait = pongTimeout
		client.maxMissedPings = maxMissed
		hub.Register(client)
		go client.WritePump()
		go client.ReadPump()
	}))
	url := "ws" + strings.TrimPrefix(srv.URL, "http")
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	require.NoError(t, err)
	return conn, func() {
		_ = conn.Close()
		srv.Close()
	}
}

func sendControlFrame(t *testing.T, conn *websocket.Conn, msgType, circleID string) {
	t.Helper()
	frame := fmt.Sprintf(`{"type":%q,"circleId":%q}`, msgType, circleID)
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(frame)))
}

func readWSMessage(t *testing.T, conn *websocket.Conn) string {
	t.Helper()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))
	_, data, err := conn.ReadMessage()
	require.NoError(t, err)
	return string(data)
}

func TestRoomMembership_SubscribeUnsubscribeAcrossRooms(t *testing.T) {
	hub := NewHub()
	auth := &dynamicAuthorizer{
		memberships: map[string]bool{
			"room-alpha:user-a": true,
			"room-beta:user-a":  true,
			"room-beta:user-b":  true,
			"room-gamma:user-b": true,
		},
	}
	hub.SetSubscriptionAuthorizer(auth)

	connA, cleanupA := dialTestClient(t, hub, "user-a")
	defer cleanupA()
	connB, cleanupB := dialTestClient(t, hub, "user-b")
	defer cleanupB()
	waitFor(t, func() bool { return hub.ClientCount() == 2 }, "both clients did not register")

	// Subscribe each client to its authorized rooms.
	sendControlFrame(t, connA, "subscribe", "room-alpha")
	sendControlFrame(t, connA, "subscribe", "room-beta")
	sendControlFrame(t, connB, "subscribe", "room-beta")
	sendControlFrame(t, connB, "subscribe", "room-gamma")

	waitFor(t, func() bool {
		return roomMemberCount(hub, "room-alpha") == 1 &&
			roomMemberCount(hub, "room-beta") == 2 &&
			roomMemberCount(hub, "room-gamma") == 1
	}, "clients did not join their authorized rooms")
	assert.Equal(t, 3, hub.RoomCount())

	// Unauthorized subscribe attempts are rejected with an error frame and do not
	// add the client to the room.
	sendControlFrame(t, connA, "subscribe", "room-gamma")
	assert.Contains(t, readWSMessage(t, connA), "forbidden")
	assert.Equal(t, 1, roomMemberCount(hub, "room-gamma"))

	sendControlFrame(t, connB, "subscribe", "room-alpha")
	assert.Contains(t, readWSMessage(t, connB), "forbidden")
	assert.Equal(t, 1, roomMemberCount(hub, "room-alpha"))

	// Broadcast to each room and verify strict room isolation.
	hub.Broadcast("room-alpha", Message{Type: "event", Payload: "alpha-1"})
	hub.Broadcast("room-gamma", Message{Type: "event", Payload: "gamma-1"})
	hub.Broadcast("room-beta", Message{Type: "event", Payload: "beta-1"})

	// user-a must receive alpha-1 then beta-1 (never gamma-1).
	assert.Contains(t, readWSMessage(t, connA), "alpha-1")
	assert.Contains(t, readWSMessage(t, connA), "beta-1")

	// user-b must receive gamma-1 then beta-1 (never alpha-1).
	assert.Contains(t, readWSMessage(t, connB), "gamma-1")
	assert.Contains(t, readWSMessage(t, connB), "beta-1")

	// Unsubscribe user-a from room-alpha; room-alpha becomes empty and is removed,
	// while user-a continues receiving room-beta broadcasts.
	sendControlFrame(t, connA, "unsubscribe", "room-alpha")
	waitFor(t, func() bool { return roomMemberCount(hub, "room-alpha") == 0 }, "user-a did not leave room-alpha")
	assert.Equal(t, 2, hub.RoomCount(), "emptied room-alpha must be removed")

	hub.Broadcast("room-alpha", Message{Type: "event", Payload: "alpha-after-unsub"})
	hub.Broadcast("room-beta", Message{Type: "event", Payload: "beta-2"})

	assert.Contains(t, readWSMessage(t, connA), "beta-2", "unsubscribed room must not deliver messages")
	assert.Contains(t, readWSMessage(t, connB), "beta-2")

	// Unsubscribe user-a from room-beta; user-b remains subscribed to room-beta.
	sendControlFrame(t, connA, "unsubscribe", "room-beta")
	waitFor(t, func() bool { return roomMemberCount(hub, "room-beta") == 1 }, "user-a did not leave room-beta")

	hub.Broadcast("room-beta", Message{Type: "event", Payload: "beta-only-b"})
	assert.Contains(t, readWSMessage(t, connB), "beta-only-b")

	// Unsubscribe user-b from its remaining rooms and verify all rooms are cleaned up.
	sendControlFrame(t, connB, "unsubscribe", "room-beta")
	sendControlFrame(t, connB, "unsubscribe", "room-gamma")
	waitFor(t, func() bool { return hub.RoomCount() == 0 }, "all rooms should be removed once empty")
}

func TestRoomMembership_EmptyCircleIDAndUnregisteredClient(t *testing.T) {
	hub := NewHub()
	hub.SetSubscriptionAuthorizer(stubAuthorizer{allowed: true})

	// Unregistered client cannot join a room.
	assert.False(t, hub.JoinRoom("room-1", "non-existent-client"))
	assert.Equal(t, 0, hub.RoomCount())

	client := NewClient(hub, nil, "user-1")
	hub.Register(client)

	// Empty circleId subscribe/unsubscribe frames are ignored safely.
	client.handleMessage([]byte(`{"type":"subscribe","circleId":""}`))
	client.handleMessage([]byte(`{"type":"unsubscribe","circleId":""}`))
	assert.Equal(t, 0, hub.RoomCount())
}

func TestBackpressure_BoundedSendBufferEnforced(t *testing.T) {
	hub := NewHub()
	// NewClient allocates a bounded send channel with capacity sendBufferSize.
	slow := NewClient(hub, nil, "slow-user")
	require.Equal(t, sendBufferSize, cap(slow.Send), "send channel must have bounded capacity")

	hub.Register(slow)
	require.True(t, hub.JoinRoom("room-bounded", slow.ID))

	// Fill the send buffer to exact capacity without draining.
	for i := 0; i < sendBufferSize; i++ {
		hub.Broadcast("room-bounded", Message{Type: "tick", Payload: i})
	}
	assert.Equal(t, sendBufferSize, len(slow.Send), "buffer should hold up to its fixed capacity")
	assert.Equal(t, sendBufferSize, cap(slow.Send), "buffer capacity must remain bounded")
	assert.Equal(t, 1, hub.ClientCount(), "client should stay registered while buffer has room")

	droppedBefore := testutil.ToFloat64(metrics.WSDroppedMessagesTotal)
	evictedBefore := testutil.ToFloat64(metrics.WSSlowClientsDisconnectedTotal)

	// One more broadcast exceeds the bound: must not block, must drop and evict.
	done := make(chan struct{})
	go func() {
		hub.Broadcast("room-bounded", Message{Type: "tick", Payload: "overflow"})
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Broadcast blocked on a full client send buffer")
	}

	assert.Equal(t, sendBufferSize, len(slow.Send), "buffered messages must never exceed channel capacity")
	assert.Equal(t, 0, hub.ClientCount(), "overflowing slow client must be unregistered")
	assert.Equal(t, 0, hub.RoomCount(), "emptied room must be cleaned up after eviction")
	assert.GreaterOrEqual(t, testutil.ToFloat64(metrics.WSDroppedMessagesTotal), droppedBefore+1)
	assert.GreaterOrEqual(t, testutil.ToFloat64(metrics.WSSlowClientsDisconnectedTotal), evictedBefore+1)
}

func TestBackpressure_SlowConsumerDoesNotStallHealthyClient(t *testing.T) {
	hub := NewHub()

	const slowCap = 2
	const totalMsgs = 10

	slow := &Client{
		ID:      "slow-client",
		UserID:  "user-slow",
		Hub:     hub,
		Send:    make(chan []byte, slowCap),
		closing: make(chan struct{}),
	}
	fast := &Client{
		ID:      "fast-client",
		UserID:  "user-fast",
		Hub:     hub,
		Send:    make(chan []byte, sendBufferSize),
		closing: make(chan struct{}),
	}

	hub.Register(slow)
	hub.Register(fast)
	require.True(t, hub.JoinRoom("room-shared", slow.ID))
	require.True(t, hub.JoinRoom("room-shared", fast.ID))

	start := time.Now()
	for i := 0; i < totalMsgs; i++ {
		hub.Broadcast("room-shared", Message{Type: "update", Payload: i})
	}
	assert.Less(t, time.Since(start), time.Second, "slow consumer must not stall Broadcast")

	// Slow client's buffer stayed bounded at slowCap and it was evicted.
	assert.Equal(t, slowCap, len(slow.Send))
	assert.Equal(t, 1, hub.ClientCount(), "only the healthy client should remain registered")
	assert.Equal(t, 1, roomMemberCount(hub, "room-shared"))

	// Healthy client received all messages in FIFO order without loss.
	require.Equal(t, totalMsgs, len(fast.Send))
	for i := 0; i < totalMsgs; i++ {
		raw := <-fast.Send
		var decoded struct {
			Type    string `json:"type"`
			Payload int    `json:"payload"`
		}
		require.NoError(t, json.Unmarshal(raw, &decoded))
		assert.Equal(t, "update", decoded.Type)
		assert.Equal(t, i, decoded.Payload)
	}
}

func TestBackpressure_SlowWebSocketConsumerDoesNotBlockFastPeer(t *testing.T) {
	const (
		roomID        = "room-live-backpressure"
		messageSize   = 64 * 1024
		maxBroadcasts = 4000
	)

	hub := NewHub()
	slowConn, cleanupSlow := dialTestClient(t, hub, "user-slow-ws")
	defer cleanupSlow()
	fastConn, cleanupFast := dialTestClient(t, hub, "user-fast-ws")
	defer cleanupFast()

	waitFor(t, func() bool { return hub.ClientCount() == 2 }, "clients did not register")
	require.True(t, hub.JoinRoom(roomID, clientIDForUser(t, hub, "user-slow-ws")))
	require.True(t, hub.JoinRoom(roomID, clientIDForUser(t, hub, "user-fast-ws")))

	// Continuously drain fastConn on a single reader goroutine.
	fastSeqs := make(chan int, 16)
	fastErrs := make(chan error, 1)
	go func() {
		for {
			_, data, err := fastConn.ReadMessage()
			if err != nil {
				fastErrs <- err
				return
			}
			var msg struct {
				Payload struct {
					Seq int `json:"seq"`
				} `json:"payload"`
			}
			if err := json.Unmarshal(data, &msg); err != nil {
				fastErrs <- err
				return
			}
			fastSeqs <- msg.Payload.Seq
		}
	}()

	payload := strings.Repeat("x", messageSize)
	deadline := time.Now().Add(20 * time.Second)
	evicted := false
	sent := 0

	// Never read from slowConn. Pacing on fastConn's receipt guarantees fastConn
	// never overflows its own buffer while slowConn saturates and is evicted.
	for i := 0; i < maxBroadcasts && time.Now().Before(deadline); i++ {
		hub.Broadcast(roomID, Message{
			Type: "state_update",
			Payload: map[string]any{
				"seq": i,
				"pad": payload,
			},
		})
		sent = i + 1

		select {
		case gotSeq := <-fastSeqs:
			require.Equal(t, i, gotSeq, "fast peer must receive every broadcast in order")
		case err := <-fastErrs:
			t.Fatalf("fast peer read failed while slow consumer was active: %v", err)
		case <-time.After(5 * time.Second):
			t.Fatalf("fast peer stalled on broadcast %d", i)
		}

		if hub.ClientCount() == 1 {
			evicted = true
			break
		}
	}

	require.True(t, evicted, "slow consumer must be evicted for backpressure")
	assert.Equal(t, 1, hub.ClientCount(), "healthy peer must remain connected after slow consumer eviction")

	// Verify slowConn's socket was closed.
	require.NoError(t, slowConn.SetReadDeadline(time.Now().Add(5*time.Second)))
	var slowErr error
	for slowErr == nil {
		if _, _, err := slowConn.ReadMessage(); err != nil {
			slowErr = err
		}
	}
	assert.Error(t, slowErr, "evicted slow consumer must observe connection closure")

	// Healthy peer continues receiving subsequent broadcasts normally.
	hub.Broadcast(roomID, Message{
		Type:    "state_update",
		Payload: map[string]any{"seq": sent, "pad": "after-eviction"},
	})
	select {
	case gotSeq := <-fastSeqs:
		assert.Equal(t, sent, gotSeq)
	case err := <-fastErrs:
		t.Fatalf("fast peer failed after slow eviction: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("fast peer did not receive post-eviction broadcast")
	}
}

func TestBackpressure_BroadcastToUserBoundedAndNonBlocking(t *testing.T) {
	hub := NewHub()

	slow := &Client{
		ID:      "u-slow-conn",
		UserID:  "user-slow-direct",
		Hub:     hub,
		Send:    make(chan []byte, 1),
		closing: make(chan struct{}),
	}
	healthy := &Client{
		ID:      "u-healthy-conn",
		UserID:  "user-healthy-direct",
		Hub:     hub,
		Send:    make(chan []byte, 4),
		closing: make(chan struct{}),
	}
	hub.Register(slow)
	hub.Register(healthy)

	// Fill slow user's buffer, then overflow it.
	hub.BroadcastToUser("user-slow-direct", Message{Type: "dm", Payload: "first"})
	assert.Equal(t, 1, len(slow.Send))

	hub.BroadcastToUser("user-slow-direct", Message{Type: "dm", Payload: "overflow"})
	assert.Equal(t, 0, hub.UserClientCount("user-slow-direct"), "overflowing user client must be evicted")

	// Healthy user continues receiving direct messages immediately.
	hub.BroadcastToUser("user-healthy-direct", Message{Type: "dm", Payload: "ok"})
	select {
	case msg := <-healthy.Send:
		assert.Contains(t, string(msg), "ok")
	case <-time.After(200 * time.Millisecond):
		t.Fatal("healthy user was stalled or did not receive message")
	}
}

func TestHeartbeat_MissedPingsCloseDeadConnection(t *testing.T) {
	hub := NewHub()
	staleBefore := testutil.ToFloat64(metrics.WSStaleConnectionsClosedTotal)

	// Long pongWait ensures the missed-ping threshold in WritePump is what closes
	// the dead connection.
	conn, cleanup := dialTestClientWithHeartbeat(
		t, hub, "user-dead-pings",
		25*time.Millisecond,
		5*time.Second,
		2,
	)
	defer cleanup()
	waitFor(t, func() bool { return hub.ClientCount() == 1 }, "client did not register")

	// Suppress pong replies to simulate a peer that stops answering heartbeats.
	conn.SetPingHandler(func(string) error { return nil })

	readErrCh := make(chan error, 1)
	go func() {
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				readErrCh <- err
				return
			}
		}
	}()

	waitFor(t, func() bool { return hub.ClientCount() == 0 }, "dead connection was not closed after missed pings")

	select {
	case err := <-readErrCh:
		assert.Error(t, err, "peer must observe connection closure on heartbeat timeout")
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for dead connection to close")
	}

	assert.GreaterOrEqual(t, testutil.ToFloat64(metrics.WSStaleConnectionsClosedTotal), staleBefore+1)
}

func TestHeartbeat_PongReadDeadlineClosesDeadConnection(t *testing.T) {
	hub := NewHub()

	// High maxMissedPings ensures ReadPump's pongWait read deadline is what closes
	// the unresponsive peer.
	conn, cleanup := dialTestClientWithHeartbeat(
		t, hub, "user-dead-pong-deadline",
		50*time.Millisecond,
		60*time.Millisecond,
		10,
	)
	defer cleanup()
	waitFor(t, func() bool { return hub.ClientCount() == 1 }, "client did not register")

	// Deliberately never read or send pongs from conn.
	waitFor(t, func() bool { return hub.ClientCount() == 0 }, "dead connection was not closed on pong read deadline")

	require.NoError(t, conn.SetReadDeadline(time.Now().Add(2*time.Second)))
	_, _, err := conn.ReadMessage()
	assert.Error(t, err, "dead connection must be closed by server after pong timeout")
}

func TestHeartbeat_HealthyClientAnsweringPingsStaysAlive(t *testing.T) {
	hub := NewHub()

	conn, cleanup := dialTestClientWithHeartbeat(
		t, hub, "user-healthy-heartbeat",
		25*time.Millisecond,
		120*time.Millisecond,
		2,
	)
	defer cleanup()
	waitFor(t, func() bool { return hub.ClientCount() == 1 }, "client did not register")

	// Default gorilla/websocket ping handler automatically responds with pong
	// while ReadMessage is pumping frames.
	msgs := make(chan []byte, 8)
	errCh := make(chan error, 1)
	go func() {
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				errCh <- err
				return
			}
			msgs <- data
		}
	}()

	// Wait past multiple ping intervals and beyond pongWait.
	time.Sleep(150 * time.Millisecond)
	assert.Equal(t, 1, hub.ClientCount(), "healthy client answering pings must remain connected")

	select {
	case err := <-errCh:
		t.Fatalf("healthy client connection closed unexpectedly: %v", err)
	default:
	}

	require.True(t, hub.JoinRoom("room-heartbeat-ok", clientIDForUser(t, hub, "user-healthy-heartbeat")))
	hub.Broadcast("room-heartbeat-ok", Message{Type: "alive", Payload: "still-here"})

	select {
	case data := <-msgs:
		assert.Contains(t, string(data), "still-here")
	case err := <-errCh:
		t.Fatalf("healthy client failed before receiving broadcast: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("healthy client did not receive broadcast after heartbeat cycles")
	}
}

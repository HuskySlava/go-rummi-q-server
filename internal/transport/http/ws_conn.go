package transport

import (
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"go-rummi-q-server/internal/ratelimit"
)

const (
	sendBuffer   = 16 // messages
	writeTimeout = 10 * time.Second

	messagesPerSecond = 20
)

// wsConn is one socket. The HTTP handler's goroutine reads from it, and only
// writeLoop writes messages to it. All methods but writeLoop may be called from
// any goroutine, and none but wait blocks.
type wsConn struct {
	socket    *websocket.Conn
	logger    *slog.Logger
	incoming  *ratelimit.Bucket // only for the goroutine that reads
	send      chan outgoing
	finishing atomic.Bool // finish was called

	done     chan struct{} // closed together with the socket
	doneOnce sync.Once
	exited   chan struct{} // closed when writeLoop returns
}

// outgoing is a message to write, or the end of the connection, or both.
type outgoing struct {
	data      []byte // nil for no message
	closeCode int    // 0 to go on
}

func newWSConn(socket *websocket.Conn, buffer int, logger *slog.Logger) *wsConn {
	return &wsConn{
		socket:   socket,
		logger:   logger,
		incoming: ratelimit.NewBucket(messagesPerSecond, time.Second),
		send:     make(chan outgoing, buffer),
		done:     make(chan struct{}),
		exited:   make(chan struct{}),
	}
}

// enqueue sends the message later. A client that is too slow to keep up is
// disconnected.
func (c *wsConn) enqueue(data []byte) { c.push(outgoing{data: data}) }

// finish closes the socket after everything queued so far and an optional last
// message are written.
func (c *wsConn) finish(data []byte, closeCode int) {
	c.finishing.Store(true)
	c.push(outgoing{data: data, closeCode: closeCode})
}

func (c *wsConn) push(o outgoing) {
	select {
	case c.send <- o:
	default:
		c.abort()
	}
}

// abort closes the socket at once.
func (c *wsConn) abort() {
	c.doneOnce.Do(func() {
		close(c.done)
		_ = c.socket.Close()
	})
}

// wait returns when the socket is closed and writeLoop has ended, so it needs a
// running writeLoop. After finish it lets the writer send the last message;
// otherwise it closes the socket itself.
func (c *wsConn) wait() {
	if !c.finishing.Load() {
		c.abort()
	}
	<-c.exited
}

// recoverReader ends only this socket if the goroutine that reads panics. It must
// be deferred directly, before the clean-up of the seat is.
func (c *wsConn) recoverReader() {
	if v := recover(); v != nil {
		c.logPanic(v)
		c.finish(nil, websocket.CloseInternalServerErr)
	}
}

// recoverWriter does the same for writeLoop, which has to write the close frame
// itself.
func (c *wsConn) recoverWriter() {
	if v := recover(); v != nil {
		c.logPanic(v)
		_ = c.socket.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseInternalServerErr, ""), time.Now().Add(writeTimeout))
	}
}

func (c *wsConn) logPanic(v any) {
	c.logger.Error("Panic in a WebSocket", "panic", fmt.Sprint(v), "stack", string(debug.Stack()))
}

// writeLoop writes queued messages until the connection ends, and then makes
// sure that the socket is closed.
func (c *wsConn) writeLoop() {
	defer close(c.exited)
	defer c.abort()
	defer c.recoverWriter()
	for {
		select {
		case <-c.done:
			return
		case o := <-c.send:
			deadline := time.Now().Add(writeTimeout)
			if o.data != nil {
				if err := c.socket.SetWriteDeadline(deadline); err != nil {
					return
				}
				if err := c.socket.WriteMessage(websocket.TextMessage, o.data); err != nil {
					return
				}
			}
			if o.closeCode != 0 {
				// The socket is closed next, so an error changes nothing.
				_ = c.socket.WriteControl(websocket.CloseMessage,
					websocket.FormatCloseMessage(o.closeCode, ""), deadline)
				return
			}
		}
	}
}

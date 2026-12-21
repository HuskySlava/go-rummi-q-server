package transport

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

const (
	sendBuffer   = 16 // messages
	writeTimeout = 10 * time.Second
)

// wsConn is one socket. The HTTP handler's goroutine reads from it, and only
// writeLoop writes messages to it. All methods but writeLoop may be called from
// any goroutine, and none but wait blocks.
type wsConn struct {
	socket    *websocket.Conn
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

func newWSConn(socket *websocket.Conn, buffer int) *wsConn {
	return &wsConn{
		socket: socket,
		send:   make(chan outgoing, buffer),
		done:   make(chan struct{}),
		exited: make(chan struct{}),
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

// writeLoop writes queued messages until the connection ends, and then makes
// sure that the socket is closed.
func (c *wsConn) writeLoop() {
	defer close(c.exited)
	defer c.abort()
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

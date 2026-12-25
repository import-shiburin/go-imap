package imapserver_test

import (
	"bufio"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
)

// idleSession records whether another session method runs while Idle is
// still busy after stop was closed.
type idleSession struct {
	imapserver.Session
	idling  int32
	overlap int32
	closed  chan struct{}
}

func (s *idleSession) Idle(w *imapserver.UpdateWriter, stop <-chan struct{}) error {
	atomic.StoreInt32(&s.idling, 1)
	defer atomic.StoreInt32(&s.idling, 0)
	<-stop
	time.Sleep(100 * time.Millisecond)
	return nil
}

func (s *idleSession) Poll(w *imapserver.UpdateWriter, allowExpunge bool) error {
	if atomic.LoadInt32(&s.idling) != 0 {
		atomic.StoreInt32(&s.overlap, 1)
	}
	return s.Session.Poll(w, allowExpunge)
}

func (s *idleSession) Close() error {
	if atomic.LoadInt32(&s.idling) != 0 {
		atomic.StoreInt32(&s.overlap, 1)
	}
	defer close(s.closed)
	return s.Session.Close()
}

func startIdle(t *testing.T) (*idleSession, net.Conn, *bufio.Reader) {
	t.Helper()

	user := imapmemserver.NewUser("user", "pass")
	if err := user.Create("INBOX", nil); err != nil {
		t.Fatal(err)
	}
	mem := imapmemserver.New()
	mem.AddUser(user)

	sess := &idleSession{closed: make(chan struct{})}
	srv := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			sess.Session = mem.NewSession()
			return sess, nil, nil
		},
		InsecureAuth: true,
	})
	t.Cleanup(func() { srv.Close() })
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ln)

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	br := bufio.NewReader(conn)
	readUntil(t, br, "* OK")
	if _, err := conn.Write([]byte("a LOGIN user pass\r\nb SELECT INBOX\r\nc IDLE\r\n")); err != nil {
		t.Fatal(err)
	}
	readUntil(t, br, "+ ")
	return sess, conn, br
}

func readUntil(t *testing.T, br *bufio.Reader, prefix string) {
	t.Helper()
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			t.Fatalf("waiting for %q: %v", prefix, err)
		}
		if strings.HasPrefix(line, prefix) {
			return
		}
	}
}

func TestIdleWaitsForSession(t *testing.T) {
	t.Run("bad line", func(t *testing.T) {
		sess, conn, br := startIdle(t)
		if _, err := conn.Write([]byte("NOT DONE\r\nd NOOP\r\n")); err != nil {
			t.Fatal(err)
		}
		readUntil(t, br, "d OK")
		if atomic.LoadInt32(&sess.overlap) != 0 {
			t.Error("the command after IDLE ran while Session.Idle was still running")
		}
	})
	t.Run("EOF", func(t *testing.T) {
		sess, conn, _ := startIdle(t)
		conn.Close()
		select {
		case <-sess.closed:
		case <-time.After(5 * time.Second):
			t.Fatal("session not closed")
		}
		if atomic.LoadInt32(&sess.overlap) != 0 {
			t.Error("Session.Close ran while Session.Idle was still running")
		}
	})
}

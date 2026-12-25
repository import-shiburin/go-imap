package imapserver_test

import (
	"bufio"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
)

// RFC 5182 section 2.2, example 1
func TestSearchSaveOnly(t *testing.T) {
	user := imapmemserver.NewUser("user", "pass")
	if err := user.Create("INBOX", nil); err != nil {
		t.Fatal(err)
	}
	for _, subject := range []string{"a", "b"} {
		msg := "Subject: " + subject + "\r\n\r\nhi\r\n"
		if _, err := user.Append("INBOX", strings.NewReader(msg), &imap.AppendOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	mem := imapmemserver.New()
	mem.AddUser(user)
	srv := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return mem.NewSession(), nil, nil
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
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := conn.Write([]byte("a LOGIN user pass\r\nb SELECT INBOX\r\nc SEARCH RETURN (SAVE) SUBJECT b\r\nd FETCH $ (UID)\r\ne LOGOUT\r\n")); err != nil {
		t.Fatal(err)
	}
	// commands run in order, so untagged lines belong to the command after
	// the last tagged response
	var search, fetch []string
	last := ""
	sc := bufio.NewScanner(conn)
	for sc.Scan() {
		line := sc.Text()
		if tag, _, _ := strings.Cut(line, " "); strings.Contains("abcde", tag) && len(tag) == 1 {
			if !strings.HasPrefix(line, tag+" OK") {
				t.Fatalf("got %q", line)
			}
			last = tag
			continue
		}
		switch last {
		case "b":
			search = append(search, line)
		case "c":
			fetch = append(fetch, line)
		}
	}
	if len(search) != 0 {
		t.Errorf("SEARCH RETURN (SAVE) sent %q, want no untagged response", search)
	}
	if len(fetch) != 1 || !strings.HasPrefix(fetch[0], "* 2 FETCH (UID 2)") {
		t.Errorf("FETCH $ sent %q, want message 2", fetch)
	}
}

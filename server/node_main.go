package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/coder/websocket"
)

// nodeIdentity is what a server keeps after it has joined.
type nodeIdentity struct {
	Origin string `json:"origin"`
	Key    string `json:"key"`
}

func nodeOrigin(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSuffix(raw, "/"))
	if err != nil || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" ||
		u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost")) {
		return "", errors.New("the first argument must be the https address of Arclet Network")
	}
	return u.Scheme + "://" + u.Host, nil
}

// joinNetwork returns this server's key: the kept one, or a new one for a
// one-time code.
func joinNetwork(ctx context.Context, file, origin, code string) (nodeIdentity, error) {
	var kept nodeIdentity
	data, err := os.ReadFile(file)
	if err == nil && json.Unmarshal(data, &kept) == nil && kept.Origin == origin && keyRE.MatchString(kept.Key) {
		return kept, nil
	}
	if err != nil && !os.IsNotExist(err) {
		return kept, err
	}
	if !keyRE.MatchString(code) {
		return kept, errors.New("this server has not joined yet: start it with the command from the admin site")
	}
	// Prove that the key can be kept before the code is spent.
	if err = os.WriteFile(file+".new", nil, 0o600); err != nil {
		return kept, err
	}
	body, _ := json.Marshal(map[string]string{"code": code})
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, origin+"/api/v1/node/join", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return kept, err
	}
	defer res.Body.Close()
	reply, _ := io.ReadAll(io.LimitReader(res.Body, 1024))
	if res.StatusCode != 200 {
		return kept, fmt.Errorf("could not join: %s", strings.TrimSpace(string(reply)))
	}
	kept = nodeIdentity{Origin: origin}
	if json.Unmarshal(reply, &kept) != nil || !keyRE.MatchString(kept.Key) {
		return kept, errors.New("could not join: unexpected answer")
	}
	kept.Origin = origin
	data, _ = json.Marshal(kept)
	if err = os.WriteFile(file+".new", data, 0o600); err != nil {
		return kept, err
	}
	return kept, os.Rename(file+".new", file)
}

// nodeClient keeps an engine connected to the main server.
type nodeClient struct {
	engine  *engine
	id      nodeIdentity
	boot    string
	hub     string // the run of the main server that owns the rooms here
	abandon *time.Timer
}

var errNodeOutdated = errors.New("this server needs an update: run the update command from the admin site")
var errNodeRemoved = errors.New("this server was removed from Arclet Network")

func (c *nodeClient) session(ctx context.Context) error {
	dial, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	conn, res, err := websocket.Dial(dial, c.id.Origin+"/api/v1/node/link", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + c.id.Key}}})
	if err != nil {
		if res != nil && res.StatusCode == 401 {
			c.engine.endAll()
			return errNodeRemoved
		}
		return errors.New("Arclet Network does not answer")
	}
	l := newSocketLink(conn, 4<<20)
	defer l.close()
	defer context.AfterFunc(ctx, l.close)()
	l.offer(frame{Kind: "hello", Hello: &nodeHello{Protocol: nodeProtocol, Version: revision, Boot: c.boot, Hub: c.hub}})
	f, ok := l.next()
	if !ok || f.Kind != "welcome" || f.Hello == nil {
		return errors.New("Arclet Network closed the connection")
	}
	if f.Hello.Protocol != nodeProtocol {
		c.engine.endAll()
		return errNodeOutdated
	}
	if c.hub != f.Hello.Hub {
		c.engine.endAll() // the main server has restarted and knows none of them
		c.hub = f.Hello.Hub
	}
	if c.abandon != nil {
		c.abandon.Stop()
		c.abandon = nil
	}
	log.Print("connected to ", c.id.Origin)
	c.engine.attach(l)
	return errors.New("connection lost")
}

func (c *nodeClient) run(ctx context.Context) {
	pause := time.Second
	for ctx.Err() == nil {
		began := time.Now()
		err := c.session(ctx)
		if ctx.Err() != nil {
			return
		}
		log.Print(err)
		if c.abandon == nil { // matches outlive a short break only
			c.abandon = time.AfterFunc(nodeGrace, c.engine.endAll)
		}
		if time.Since(began) > time.Minute {
			pause = time.Second
		}
		if err == errNodeRemoved || err == errNodeOutdated {
			pause = time.Minute
		}
		select {
		case <-ctx.Done():
		case <-time.After(pause):
		}
		pause = min(2*pause, 30*time.Second)
	}
}

// runNode is `/arclet node https://arcletos.com [CODE]`: a server that only runs
// matches and has neither the database nor the website.
func runNode(args []string) error {
	origin, err := nodeOrigin(args[0])
	if err != nil {
		return err
	}
	code := ""
	if len(args) > 1 {
		code = args[1]
	}
	dir := os.Getenv("ARCLET_NODE_DIR")
	if dir == "" {
		dir = "/data"
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	id, err := joinNetwork(ctx, filepath.Join(dir, "node.json"), origin, code)
	if err != nil {
		return err
	}
	e, err := startEngine(matchPort)
	if err != nil {
		return err
	}
	done := make(chan struct{})
	link, unlink := context.WithCancel(context.Background())
	c := &nodeClient{engine: e, id: id, boot: secret(16)}
	go func() { c.run(link); close(done) }()
	<-ctx.Done()
	e.shutdown() // the last saves still travel over the link
	time.Sleep(200 * time.Millisecond)
	unlink()
	<-done
	return nil
}

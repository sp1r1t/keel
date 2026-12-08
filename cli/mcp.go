package main

// The broker's MCP filter. Happier gives every Claude session an MCP server on the host
// (http://127.0.0.1:<port>/). Some of its tools act on the whole Happier account, for
// example action_execute can start a session on any machine, including the host. A
// sandboxed Claude therefore reaches that server only through the broker, which lets
// through an allowlist of tools and refuses everything else.
//
// Routes: keel agent claude (on the host) registers a route, a random ID tied to one
// sandbox and one Happier MCP address, and gives Claude the URL /v1/mcp/<route>. The
// broker forwards only routes that belong to the calling sandbox, so a sandbox cannot use
// the broker to reach other ports on the host.

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// defaultHappierTools are the Happier MCP tools a sandboxed session may use: they only
// touch the session itself. The broker config's happier_mcp_tools replaces this list.
var defaultHappierTools = []string{"change_title", "session_goal_get", "session_goal_set", "session_goal_clear"}

type mcpRoute struct {
	Sandbox string    `json:"sandbox"`
	Target  string    `json:"target"`
	Created time.Time `json:"created"`
}

func mcpRouteDir() string { return filepath.Join(home(), ".local", "state", "keel", "mcp") }

var routeID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// checkMCPTarget accepts only plain http on a loopback address of this machine.
func checkMCPTarget(target string) error {
	u, err := url.Parse(target)
	if err != nil || u.Scheme != "http" || u.User != nil {
		return fmt.Errorf("MCP target %q is not a plain http URL", target)
	}
	if ip := net.ParseIP(u.Hostname()); ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("MCP target %q is not on a loopback address", target)
	}
	return nil
}

// addMCPRoute registers a route from a sandbox to a Happier MCP server and returns its ID.
func addMCPRoute(sandbox, target string) (string, error) {
	if err := checkMCPTarget(target); err != nil {
		return "", err
	}
	if err := os.MkdirAll(mcpRouteDir(), 0o700); err != nil {
		return "", err
	}
	pruneMCPRoutes(30 * 24 * time.Hour)
	b := make([]byte, 16)
	rand.Read(b)
	id := hex.EncodeToString(b)
	data, _ := json.Marshal(mcpRoute{Sandbox: sandbox, Target: target, Created: time.Now()})
	return id, os.WriteFile(filepath.Join(mcpRouteDir(), id+".json"), data, 0o600)
}

func loadMCPRoute(id string) (*mcpRoute, error) {
	if !routeID.MatchString(id) {
		return nil, errors.New("bad route")
	}
	b, err := os.ReadFile(filepath.Join(mcpRouteDir(), id+".json"))
	if err != nil {
		return nil, errors.New("unknown route")
	}
	r := &mcpRoute{}
	if err := json.Unmarshal(b, r); err != nil {
		return nil, err
	}
	return r, checkMCPTarget(r.Target)
}

// pruneMCPRoutes deletes routes older than maxAge. Routes of ended sessions are also
// deleted when the broker finds their target gone.
func pruneMCPRoutes(maxAge time.Duration) {
	entries, _ := os.ReadDir(mcpRouteDir())
	for _, e := range entries {
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > maxAge {
			os.Remove(filepath.Join(mcpRouteDir(), e.Name()))
		}
	}
}

// mcpFilter decides which JSON-RPC messages pass.
type mcpFilter struct{ tools map[string]bool }

func newMCPFilter(c *BrokerConfig) *mcpFilter {
	list := c.HappierTools
	if list == nil {
		list = defaultHappierTools
	}
	f := &mcpFilter{tools: map[string]bool{}}
	for _, t := range list {
		f.tools[t] = true
	}
	return f
}

type rpcMessage struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params struct {
		Name string `json:"name"`
	} `json:"params"`
}

// checkRequest returns why a message from the sandbox is refused, or "" if it may pass.
// Responses to the server's own requests (no method) pass.
func (f *mcpFilter) checkRequest(m rpcMessage) string {
	switch {
	case m.Method == "", m.Method == "initialize", m.Method == "ping", m.Method == "tools/list",
		strings.HasPrefix(m.Method, "notifications/"):
		return ""
	case m.Method == "tools/call":
		if f.tools[m.Params.Name] {
			return ""
		}
		return fmt.Sprintf("keel: the Happier tool %s is not available in a sandbox (allowed: %s)", m.Params.Name, f.allowed())
	}
	return fmt.Sprintf("keel: the MCP method %s is not available in a sandbox", m.Method)
}

func (f *mcpFilter) allowed() string {
	var names []string
	for _, t := range defaultHappierTools {
		if f.tools[t] {
			names = append(names, t)
		}
	}
	for t := range f.tools {
		if !contains(defaultHappierTools, t) {
			names = append(names, t)
		}
	}
	return strings.Join(names, ", ")
}

// filterResponse removes tools that are not allowed from a tools/list result and drops
// the server's resource capability. It returns the message unchanged if there is nothing to filter.
func (f *mcpFilter) filterResponse(raw []byte) []byte {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return raw
	}
	res, ok := m["result"].(map[string]any)
	if !ok {
		return raw
	}
	changed := false
	if tools, ok := res["tools"].([]any); ok {
		kept := []any{}
		for _, t := range tools {
			if tm, ok := t.(map[string]any); ok && f.tools[fmt.Sprint(tm["name"])] {
				kept = append(kept, t)
			}
		}
		res["tools"], changed = kept, true
	}
	if caps, ok := res["capabilities"].(map[string]any); ok {
		for k := range caps {
			if k != "tools" {
				delete(caps, k)
				changed = true
			}
		}
	}
	if !changed {
		return raw
	}
	out, err := json.Marshal(m)
	if err != nil {
		return raw
	}
	return out
}

func rpcError(id json.RawMessage, msg string) []byte {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -32601, "message": msg}})
	return b
}

var mcpForwardHeaders = []string{"Content-Type", "Accept", "Mcp-Session-Id", "Mcp-Protocol-Version", "Last-Event-Id"}

func handleMCP(w http.ResponseWriter, req *http.Request) {
	route, err := loadMCPRoute(req.PathValue("route"))
	if err != nil {
		http.Error(w, "keel: unknown MCP route for this sandbox", http.StatusNotFound)
		return
	}
	// Claude sends the sandbox's token, and then the route must belong to that sandbox.
	// Cursor cannot put the token into the header (it does not expand variables there),
	// so without a token the route ID alone identifies the sandbox: it is random, made
	// for one session and given only to that sandbox.
	name := route.Sandbox
	if req.Header.Get("Authorization") != "" {
		if name, _, err = caller(req); err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		if route.Sandbox != name {
			http.Error(w, "keel: unknown MCP route for this sandbox", http.StatusNotFound)
			return
		}
	}
	c, err := loadBrokerConfig()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	f := newMCPFilter(c)
	var body []byte
	if req.Method == http.MethodPost {
		if body, err = io.ReadAll(io.LimitReader(req.Body, 8<<20)); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var m rpcMessage
		if bytes.HasPrefix(bytes.TrimSpace(body), []byte("[")) {
			w.Header().Set("Content-Type", "application/json")
			w.Write(rpcError(nil, "keel: JSON-RPC batches are not supported"))
			return
		}
		if err := json.Unmarshal(body, &m); err != nil {
			http.Error(w, "keel: not a JSON-RPC message", http.StatusBadRequest)
			return
		}
		if why := f.checkRequest(m); why != "" {
			logRequest(name, []string{"mcp", m.Method, m.Params.Name}, "refused")
			if len(m.ID) == 0 { // a notification: nothing to answer
				w.WriteHeader(http.StatusAccepted)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Write(rpcError(m.ID, why))
			return
		}
		if m.Method == "tools/call" {
			logRequest(name, []string{"mcp", m.Method, m.Params.Name}, "allowed")
		}
	} else if req.Method != http.MethodGet && req.Method != http.MethodDelete {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	out, err := http.NewRequestWithContext(req.Context(), req.Method, route.Target, bytes.NewReader(body))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	for _, h := range mcpForwardHeaders {
		if v := req.Header.Get(h); v != "" {
			out.Header.Set(h, v)
		}
	}
	resp, err := http.DefaultTransport.RoundTrip(out)
	if err != nil {
		var op *net.OpError
		if errors.As(err, &op) && op.Op == "dial" { // the Happier session has ended
			os.Remove(filepath.Join(mcpRouteDir(), req.PathValue("route")+".json"))
		}
		http.Error(w, "keel: the Happier session's MCP server does not answer", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for _, h := range []string{"Content-Type", "Mcp-Session-Id"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	ct := resp.Header.Get("Content-Type")
	switch {
	case strings.HasPrefix(ct, "text/event-stream"):
		w.WriteHeader(resp.StatusCode)
		copyEvents(w, resp.Body, f)
	case strings.HasPrefix(ct, "application/json"):
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		b = f.filterResponse(b)
		w.Header().Set("Content-Length", fmt.Sprint(len(b)))
		w.WriteHeader(resp.StatusCode)
		w.Write(b)
	default:
		w.WriteHeader(resp.StatusCode)
		io.Copy(w, resp.Body)
	}
}

// copyEvents passes a server-sent event stream through, filtering each data line, and
// flushes after every event so notifications arrive at once.
func copyEvents(w http.ResponseWriter, r io.Reader, f *mcpFilter) {
	fl, _ := w.(http.Flusher)
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 32<<20)
	for sc.Scan() {
		line := sc.Bytes()
		if data, ok := bytes.CutPrefix(line, []byte("data: ")); ok {
			line = append([]byte("data: "), f.filterResponse(data)...)
		}
		w.Write(line)
		w.Write([]byte("\n"))
		if len(line) == 0 && fl != nil {
			fl.Flush()
		}
	}
	if fl != nil {
		fl.Flush()
	}
}

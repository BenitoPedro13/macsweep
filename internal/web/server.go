// Package web serves the local UI on 127.0.0.1. Destructive calls need a
// per-launch token embedded in the page, and the Host header is checked so a
// random website cannot drive the API through DNS rebinding.
package web

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/BenitoPedro13/macsweep/internal/clean"
	"github.com/BenitoPedro13/macsweep/internal/fsize"
	"github.com/BenitoPedro13/macsweep/internal/rules"
	"github.com/BenitoPedro13/macsweep/internal/safety"
)

//go:embed static
var static embed.FS

type Server struct {
	env   *rules.Env
	guard *safety.Guard
	token string
	addr  string

	mu   sync.Mutex
	last map[string]rules.Result
	tree map[string]treeResp
}

func New(env *rules.Env, guard *safety.Guard, port int) *Server {
	b := make([]byte, 16)
	rand.Read(b)
	return &Server{
		env: env, guard: guard, token: hex.EncodeToString(b),
		addr: fmt.Sprintf("127.0.0.1:%d", port),
		last: map[string]rules.Result{}, tree: map[string]treeResp{},
	}
}

func (s *Server) URL() string { return "http://" + s.addr }

func (s *Server) ListenAndServe() error {
	mux := http.NewServeMux()
	sub, _ := fs.Sub(static, "static")
	mux.HandleFunc("GET /{$}", s.index)
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(sub)))
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("GET /api/disk", s.disk)
	mux.HandleFunc("GET /api/rules", s.rulesList)
	mux.HandleFunc("GET /api/scan/{id}", s.scan)
	mux.HandleFunc("POST /api/clean/{id}", s.clean)
	mux.HandleFunc("GET /api/tree", s.treeHandler)
	ln, err := net.Listen("tcp", s.addr)
	if err != nil {
		return err
	}
	return http.Serve(ln, s.hostGuard(mux))
}

func (s *Server) hostGuard(next http.Handler) http.Handler {
	_, port, _ := net.SplitHostPort(s.addr)
	ok := map[string]bool{"127.0.0.1:" + port: true, "localhost:" + port: true}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !ok[r.Host] {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self'; script-src 'self'")
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	page, _ := static.ReadFile("static/index.html")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write([]byte(strings.Replace(string(page), "{{TOKEN}}", s.token, 1)))
}

func (s *Server) disk(w http.ResponseWriter, r *http.Request) {
	total, avail, err := fsize.Free(s.env.Home)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"total": total, "free": avail, "used": total - avail, "home": s.env.Home})
}

func (s *Server) rulesList(w http.ResponseWriter, r *http.Request) {
	auto := map[string]bool{}
	for _, id := range s.env.Cfg.AutoRules {
		auto[id] = true
	}
	type item struct {
		*rules.Rule
		Auto bool `json:"auto"`
	}
	out := make([]item, len(rules.All))
	for i, r := range rules.All {
		out[i] = item{r, auto[r.ID]}
	}
	writeJSON(w, 200, out)
}

func (s *Server) scan(w http.ResponseWriter, r *http.Request) {
	rule := rules.ByID(r.PathValue("id"))
	if rule == nil {
		writeJSON(w, 404, map[string]string{"error": "regra desconhecida"})
		return
	}
	res := rule.Scan(r.Context(), s.env)
	s.mu.Lock()
	s.last[rule.ID] = res
	s.mu.Unlock()
	writeJSON(w, 200, res)
}

func (s *Server) clean(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Macsweep-Token") != s.token {
		writeJSON(w, 403, map[string]string{"error": "token inválido: recarregue a página"})
		return
	}
	id := r.PathValue("id")
	var body struct {
		Paths  []string `json:"paths"`
		DryRun bool     `json:"dryRun"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	s.mu.Lock()
	res, ok := s.last[id]
	s.mu.Unlock()
	if !ok {
		writeJSON(w, 409, map[string]string{"error": "faça a varredura desta regra antes de limpar"})
		return
	}
	// Cleaning must finish even if the tab is closed mid-way.
	rep, err := clean.Run(context.WithoutCancel(r.Context()), s.env.Home, s.guard, res, body.Paths, body.DryRun)
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	if !body.DryRun {
		s.mu.Lock()
		delete(s.last, id)
		s.tree = map[string]treeResp{}
		s.mu.Unlock()
	}
	writeJSON(w, 200, rep)
}

type treeResp struct {
	Path     string        `json:"path"`
	Parent   string        `json:"parent,omitempty"`
	Total    int64         `json:"total"`
	Children []fsize.Entry `json:"children"`
	Errors   int64         `json:"errors"`
}

func (s *Server) treeHandler(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	if p == "" {
		p = s.env.Home
	}
	if !filepath.IsAbs(p) {
		writeJSON(w, 400, map[string]string{"error": "caminho precisa ser absoluto"})
		return
	}
	p = filepath.Clean(p)
	s.mu.Lock()
	cached, ok := s.tree[p]
	s.mu.Unlock()
	if ok && r.URL.Query().Get("refresh") == "" {
		writeJSON(w, 200, cached)
		return
	}
	kids, err := fsize.Children(r.Context(), p)
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	sort.Slice(kids, func(i, j int) bool { return kids[i].Bytes > kids[j].Bytes })
	resp := treeResp{Path: p, Children: kids}
	if p != "/" {
		resp.Parent = filepath.Dir(p)
	}
	for _, k := range kids {
		resp.Total += k.Bytes
		resp.Errors += k.Errors
	}
	s.mu.Lock()
	s.tree[p] = resp
	s.mu.Unlock()
	writeJSON(w, 200, resp)
}

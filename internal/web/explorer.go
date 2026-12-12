package web

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/BenitoPedro13/macsweep/internal/clean"
	"github.com/BenitoPedro13/macsweep/internal/fsize"
	"github.com/BenitoPedro13/macsweep/internal/rules"
	"github.com/BenitoPedro13/macsweep/internal/safety"
	"github.com/BenitoPedro13/macsweep/internal/trash"
)

func (s *Server) authorized(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get("X-Macsweep-Token") != s.token {
		writeJSON(w, 403, map[string]string{"error": "token inválido: recarregue a página"})
		return false
	}
	return true
}

func absPath(w http.ResponseWriter, raw string) (string, bool) {
	if !filepath.IsAbs(raw) {
		writeJSON(w, 400, map[string]string{"error": "caminho precisa ser absoluto"})
		return "", false
	}
	return filepath.Clean(raw), true
}

type listEntry struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	IsDir    bool   `json:"isDir"`
	Note     string `json:"note,omitempty"`
	CanTrash bool   `json:"canTrash"`
	Blocked  string `json:"blocked,omitempty"` // why it cannot be moved to the Trash
}

// list returns a folder's children right away; sizes come from /api/size so
// the page can fill them in one by one instead of waiting for the slowest.
func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	p, ok := absPath(w, r.URL.Query().Get("path"))
	if !ok {
		return
	}
	des, err := os.ReadDir(p)
	if err != nil {
		msg := err.Error()
		if os.IsPermission(err) {
			msg = "o macOS não deixa ler esta pasta sem Acesso Total ao Disco"
		}
		writeJSON(w, 400, map[string]string{"error": msg})
		return
	}
	out := make([]listEntry, 0, len(des))
	s.mu.Lock()
	for _, d := range des {
		child := canonical(filepath.Join(p, d.Name()))
		e := listEntry{Name: d.Name(), Path: child, IsDir: d.IsDir(), Note: noteFor(s.env.Home, child)}
		if err := s.guard.Check(child, true); err == nil {
			e.CanTrash = true
		} else {
			e.Blocked = err.Error()
		}
		s.listed[child] = true
		out = append(out, e)
	}
	s.mu.Unlock()
	parent := ""
	if p != "/" {
		parent = filepath.Dir(p)
	}
	writeJSON(w, 200, map[string]any{"path": p, "parent": parent, "note": noteFor(s.env.Home, canonical(p)), "children": out})
}

func (s *Server) size(w http.ResponseWriter, r *http.Request) {
	p, ok := absPath(w, r.URL.Query().Get("path"))
	if !ok {
		return
	}
	s.mu.Lock()
	u, cached := s.sizes[p]
	s.mu.Unlock()
	if !cached || r.URL.Query().Get("refresh") != "" {
		u = fsize.Measure(r.Context(), p)
		if r.Context().Err() != nil {
			return
		}
		s.mu.Lock()
		s.sizes[p] = u
		s.mu.Unlock()
	}
	writeJSON(w, 200, u)
}

// inspect tells the confirmation dialog whether a folder holds something that
// looks like a secret or a repository.
func (s *Server) inspect(w http.ResponseWriter, r *http.Request) {
	p, ok := absPath(w, r.URL.Query().Get("path"))
	if !ok {
		return
	}
	writeJSON(w, 200, map[string]string{"secret": safety.FindSecret(p)})
}

func (s *Server) trashItem(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(w, r) {
		return
	}
	var body struct{ Path string }
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	p := filepath.Clean(body.Path)
	s.mu.Lock()
	listed := s.listed[p]
	u := s.sizes[p]
	s.mu.Unlock()
	if !listed {
		writeJSON(w, 400, map[string]string{"error": "abra a pasta no explorador antes"})
		return
	}
	if err := s.guard.Check(p, true); err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	rep := clean.Report{Rule: "explorer", Action: "trash", At: time.Now(), Estimated: u.Reclaimable,
		Outcomes: []clean.Outcome{{Label: p, Path: p, Estimated: u.Reclaimable}}}
	if err := trash.Move(s.env.Home, p); err != nil {
		rep.Outcomes[0].Error = err.Error()
		clean.Audit(s.env.Home, rep)
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	rep.Outcomes[0].Done = true
	clean.Audit(s.env.Home, rep)
	s.mu.Lock()
	s.sizes = map[string]fsize.Usage{}
	delete(s.last, "trash")
	s.mu.Unlock()
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) reveal(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(w, r) {
		return
	}
	var body struct{ Path string }
	json.NewDecoder(r.Body).Decode(&body)
	p, ok := absPath(w, body.Path)
	if !ok {
		return
	}
	if err := exec.Command("open", "-R", p).Run(); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

var terminalNames = map[string]string{
	"iTerm.app": "iTerm", "Apple_Terminal": "Terminal", "WarpTerminal": "Warp",
	"ghostty": "Ghostty", "WezTerm": "WezTerm", "vscode": "o editor (VS Code ou Cursor)",
	"Hyper": "Hyper", "tmux": "o app de terminal onde o tmux roda",
}

func (s *Server) permissions(w http.ResponseWriter, r *http.Request) {
	term := terminalNames[os.Getenv("TERM_PROGRAM")]
	if term == "" {
		term = "o app de terminal"
	}
	writeJSON(w, 200, map[string]any{"fullDiskAccess": rules.HasFullDiskAccess(s.env.Home), "terminal": term})
}

// openSettings opens System Settings on the Full Disk Access list. macOS does
// not let any app grant itself this permission; the user flips the switch.
func (s *Server) openSettings(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(w, r) {
		return
	}
	if err := exec.Command("open", "x-apple.systempreferences:com.apple.preference.security?Privacy_AllFiles").Run(); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) startDocker(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(w, r) {
		return
	}
	if err := exec.Command("open", "-a", "Docker").Run(); err != nil {
		writeJSON(w, 500, map[string]string{"error": "não encontrei o Docker Desktop instalado"})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

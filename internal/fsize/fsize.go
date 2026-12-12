// Package fsize measures how much disk a path really occupies.
//
// It counts allocated blocks (not apparent size), so sparse files such as
// Docker.raw report what they actually use. It also tracks hard links: a file
// is only "reclaimable" if every one of its links lives inside the measured
// tree. That matters for pnpm, whose node_modules folders are hard links into
// the global store — deleting them alone frees almost nothing.
package fsize

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
)

type Usage struct {
	Bytes       int64 `json:"bytes"`       // allocated on disk, hard links counted once
	Reclaimable int64 `json:"reclaimable"` // bytes freed if the whole tree is deleted
	Files       int64 `json:"files"`
	Errors      int64 `json:"errors"` // entries that could not be read (permissions)
}

type inodeKey struct {
	dev int32
	ino uint64
}

type inodeInfo struct {
	nlink uint16
	seen  uint16
	size  int64
}

type walker struct {
	ctx   context.Context
	dev   int32
	sem   chan struct{}
	wg    sync.WaitGroup
	bytes atomic.Int64
	recl  atomic.Int64
	files atomic.Int64
	errs  atomic.Int64

	mu    sync.Mutex
	links map[inodeKey]*inodeInfo
}

// Measure walks root without following symlinks or crossing volumes.
func Measure(ctx context.Context, root string) Usage {
	var st syscall.Stat_t
	if err := syscall.Lstat(root, &st); err != nil {
		return Usage{Errors: 1}
	}
	w := &walker{
		ctx:   ctx,
		dev:   st.Dev,
		sem:   make(chan struct{}, runtime.NumCPU()*4),
		links: map[inodeKey]*inodeInfo{},
	}
	if st.Mode&syscall.S_IFMT != syscall.S_IFDIR {
		w.file(&st)
	} else {
		size := st.Blocks * 512
		w.bytes.Add(size)
		w.recl.Add(size)
		w.dir(root)
		w.wg.Wait()
	}
	for _, info := range w.links {
		if info.seen >= info.nlink {
			w.recl.Add(info.size)
		}
	}
	return Usage{Bytes: w.bytes.Load(), Reclaimable: w.recl.Load(), Files: w.files.Load(), Errors: w.errs.Load()}
}

func (w *walker) file(st *syscall.Stat_t) {
	w.files.Add(1)
	size := st.Blocks * 512
	if st.Nlink <= 1 {
		w.bytes.Add(size)
		w.recl.Add(size)
		return
	}
	key := inodeKey{st.Dev, st.Ino}
	w.mu.Lock()
	info, ok := w.links[key]
	if !ok {
		info = &inodeInfo{nlink: st.Nlink, size: size}
		w.links[key] = info
		w.bytes.Add(size)
	}
	info.seen++
	w.mu.Unlock()
}

func (w *walker) dir(path string) {
	if w.ctx.Err() != nil {
		return
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		w.errs.Add(1)
		return
	}
	for _, e := range entries {
		p := filepath.Join(path, e.Name())
		var st syscall.Stat_t
		if err := syscall.Lstat(p, &st); err != nil {
			w.errs.Add(1)
			continue
		}
		if st.Dev != w.dev {
			continue
		}
		if st.Mode&syscall.S_IFMT != syscall.S_IFDIR {
			w.file(&st)
			continue
		}
		size := st.Blocks * 512
		w.bytes.Add(size)
		w.recl.Add(size)
		select {
		case w.sem <- struct{}{}:
			w.wg.Add(1)
			go func() {
				defer w.wg.Done()
				defer func() { <-w.sem }()
				w.dir(p)
			}()
		default:
			w.dir(p)
		}
	}
}

// Entry is one child of a directory with its measured usage.
type Entry struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	IsDir bool   `json:"isDir"`
	Usage
}

// Children measures every direct child of dir in parallel.
func Children(ctx context.Context, dir string) ([]Entry, error) {
	des, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, len(des))
	sem := make(chan struct{}, 6)
	var wg sync.WaitGroup
	for i, de := range des {
		p := filepath.Join(dir, de.Name())
		out[i] = Entry{Name: de.Name(), Path: p, IsDir: de.IsDir()}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			out[i].Usage = Measure(ctx, p)
		}()
	}
	wg.Wait()
	return out, nil
}

// Free returns total and available bytes of the volume holding path.
func Free(path string) (total, avail int64, err error) {
	var s syscall.Statfs_t
	if err = syscall.Statfs(path, &s); err != nil {
		return
	}
	return int64(s.Blocks) * int64(s.Bsize), int64(s.Bavail) * int64(s.Bsize), nil
}

package scan

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/config"
	"gosopds/internal/store"
)

type PendingInpx struct {
	Rel  string
	Abs  string
	Size int64
}

func FindPendingInpx(st *store.Store, cfg config.Config) []PendingInpx {
	var out []PendingInpx
	// При выключенном импорте INPX такие файлы вообще игнорируются — ждать их незачем.
	if cfg.RootLib == "" || !cfg.InpxEnable {
		return out
	}
	visited := make(map[dirKey]bool)
	queue := []string{cfg.RootLib}
	for len(queue) > 0 {
		dir := queue[0]
		queue = queue[1:]
		if key, err := statKey(dir); err == nil {
			if visited[key] {
				continue
			}
			visited[key] = true
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if dir == cfg.RootLib && name == config.IncompleteDirName {
				continue
			}
			if e.Type()&fs.ModeSymlink != 0 {
				target, terr := os.Stat(filepath.Join(dir, name))
				if terr != nil {
					continue
				}
				if target.IsDir() {
					queue = append(queue, filepath.Join(dir, name))
					continue
				}
			} else if e.IsDir() {
				queue = append(queue, filepath.Join(dir, name))
				continue
			}
			if !strings.EqualFold(path.Ext(name), ".inpx") {
				continue
			}
			abs := filepath.Join(dir, name)
			fi, err := os.Stat(abs)
			if err != nil {
				continue
			}
			rel, err := filepath.Rel(cfg.RootLib, abs)
			if err != nil {
				continue
			}
			rel = filepath.ToSlash(rel)
			pending := false
			_ = st.View(func(tx *bolt.Tx) error {
				node, ok := store.GetCatalogNode(tx, rel)
				if !ok || node.CatType != store.CatInpx || node.Size != fi.Size() {
					pending = true
				}
				return nil
			})
			if pending {
				out = append(out, PendingInpx{Rel: rel, Abs: abs, Size: fi.Size()})
			}
		}
	}
	return out
}

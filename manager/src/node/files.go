package node

import (
	"archive/zip"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// The files this node is willing to show.
//
// The manager keeps the code that reads what these files *mean* -- save headers,
// mod settings, config.ini -- and this node keeps the files themselves, because
// they are on this node's disk and nowhere else. So the surface is deliberately
// small and named: four roots, and no way to name a path outside them.
//
// `data` is the game's own data directory (the base mod, the example settings),
// `config` is where server-settings.json and mod-settings.dat live, `mods` and
// `saves` are what they say.

var rootNames = []string{"saves", "mods", "config", "data"}

func (n *Node) roots() map[string]string {
	if paths, ok := n.activeProfile(); ok {
		return map[string]string{
			"saves":  paths.SavesDir,
			"mods":   paths.ModsDir,
			"config": paths.Dir,
			"data":   filepath.Join(n.dir, "data"),
		}
	}
	return map[string]string{
		"saves":  filepath.Join(n.dir, "saves"),
		"mods":   filepath.Join(n.dir, "mods"),
		"config": filepath.Join(n.dir, "config"),
		"data":   filepath.Join(n.dir, "data"),
	}
}

// resolve turns a request path into a real one, or refuses it.
//
// Cleaning against an absolute path is what stops traversal: ".." can only ever
// walk back to "/", which is then joined under the root, so "../config.ini" lands
// inside the root rather than above it. The prefix check afterwards is the second
// belt, for a root that is itself a symlink.
func (n *Node) resolve(root, rel string) (string, error) {
	base, known := n.roots()[root]
	if !known {
		return "", fmt.Errorf("unknown root %q", root)
	}

	full := filepath.Join(base, filepath.Clean("/"+rel))

	if full != base && !strings.HasPrefix(full, base+string(os.PathSeparator)) {
		return "", fmt.Errorf("%q is outside %s", rel, root)
	}

	return full, nil
}

type fileEntry struct {
	Name    string    `json:"name"`
	Size    int64     `json:"size"`
	IsDir   bool      `json:"is_dir"`
	ModTime time.Time `json:"mod_time"`
}

// listRoot reports a root's direct children, which is what a page needs to render
// a list without asking for every file one at a time.
func (n *Node) listRoot(root, sub string) ([]fileEntry, error) {
	dir, err := n.resolve(root, sub)
	if err != nil {
		return nil, err
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	out := make([]fileEntry, 0, len(entries))
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			continue
		}
		out = append(out, fileEntry{
			Name:    entry.Name(),
			Size:    info.Size(),
			IsDir:   entry.IsDir(),
			ModTime: info.ModTime(),
		})
	}

	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// readFile streams a file. Ranges are not implemented: the manager downloads a
// whole save or a whole settings file, and a partial read has no caller.
func (n *Node) readFile(root, rel string) (io.ReadCloser, os.FileInfo, error) {
	path, err := n.resolve(root, rel)
	if err != nil {
		return nil, nil, err
	}

	info, err := os.Stat(path)
	if err != nil {
		return nil, nil, err
	}
	if info.IsDir() {
		return nil, nil, fmt.Errorf("%s is a directory", rel)
	}

	file, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}

	return file, info, nil
}

// writeFile puts bytes in place atomically, so a half-written save or settings file
// is never left where the next read would find it.
func (n *Node) writeFile(root, rel string, source io.Reader) error {
	path, err := n.resolve(root, rel)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}

	partial := path + ".part"
	file, err := os.Create(partial)
	if err != nil {
		return err
	}

	if _, err := io.Copy(file, source); err != nil {
		file.Close()
		os.Remove(partial)
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		os.Remove(partial)
		return err
	}
	if err := file.Close(); err != nil {
		os.Remove(partial)
		return err
	}

	return os.Rename(partial, path)
}

func (n *Node) removeFile(root, rel string) error {
	path, err := n.resolve(root, rel)
	if err != nil {
		return err
	}

	if path == n.roots()[root] {
		return fmt.Errorf("refusing to remove the root itself")
	}

	return os.RemoveAll(path)
}

// levelData pulls one member out of a save archive.
//
// The manager decodes the save header itself -- it has the parser, and the header is
// a pure byte stream with nothing local about it -- but a save is tens of megabytes
// under a bind mount, and sending the whole file so the manager can read the first
// few kilobytes of a zip member is waste on every page load.
//
// The member is matched on its base name: a save stores everything under its own
// folder inside the archive ("_autosave1/level-init.dat"), so comparing the whole
// entry name against "level-init.dat" matches nothing at all.
func (n *Node) levelData(root, rel, member string) (io.ReadCloser, error) {
	path, err := n.resolve(root, rel)
	if err != nil {
		return nil, err
	}

	archive, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}

	for _, entry := range archive.File {
		if filepath.Base(entry.Name) != member {
			continue
		}

		reader, err := entry.Open()
		if err != nil {
			archive.Close()
			return nil, err
		}

		// The archive stays open for as long as the reader is used, so closing the
		// member has to close the archive with it.
		return &memberReader{ReadCloser: reader, archive: archive}, nil
	}

	archive.Close()
	return nil, fmt.Errorf("%s has no %s", rel, member)
}

// memberReader keeps the archive alive until the caller has finished the member.
type memberReader struct {
	io.ReadCloser
	archive *zip.ReadCloser
}

func (m *memberReader) Close() error {
	err := m.ReadCloser.Close()
	if closeErr := m.archive.Close(); err == nil {
		err = closeErr
	}
	return err
}

func (n *Node) handleList(w http.ResponseWriter, r *http.Request) {
	entries, err := n.listRoot(r.PathValue("root"), "")
	if err != nil {
		errorJSON(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, entries)
}

func (n *Node) handleRead(w http.ResponseWriter, r *http.Request) {
	file, info, err := n.readFile(r.PathValue("root"), r.PathValue("path"))
	if err != nil {
		errorJSON(w, http.StatusNotFound, err)
		return
	}
	defer file.Close()

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-File-ModTime", info.ModTime().UTC().Format(time.RFC3339))

	if _, err := io.Copy(w, file); err != nil {
		log.Printf("streaming %s failed: %v", r.PathValue("path"), err)
	}
}

func (n *Node) handleWrite(w http.ResponseWriter, r *http.Request) {
	if err := n.writeFile(r.PathValue("root"), r.PathValue("path"), r.Body); err != nil {
		errorJSON(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"written": r.PathValue("path")})
}

func (n *Node) handleRemove(w http.ResponseWriter, r *http.Request) {
	if err := n.removeFile(r.PathValue("root"), r.PathValue("path")); err != nil {
		errorJSON(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"removed": r.PathValue("path")})
}

// serveFile streams one known file, for the endpoints that are really "a fixed
// path on this node" rather than a general file API.
func (n *Node) serveFile(w http.ResponseWriter, root, rel string) {
	file, info, err := n.readFile(root, rel)
	if err != nil {
		errorJSON(w, http.StatusNotFound, err)
		return
	}
	defer file.Close()

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-File-ModTime", info.ModTime().UTC().Format(time.RFC3339))

	if _, err := io.Copy(w, file); err != nil {
		log.Printf("[%s] streaming %s failed: %v", n.instance, rel, err)
	}
}

package meta

import (
	"bytes"
	"io"
	"os"
	"strings"
	"sync"
)

const readLimit = 64 * 1024

// PageMeta holds extracted HTML head fields.
type PageMeta struct {
	Title   string
	Date    string
	Summary string
	Tags    []string
	Missing bool // true when any required meta is absent
}

// cacheKey is based on stable file attributes to detect changes.
type cacheKey struct {
	path  string
	inode uint64
	mtime int64
	size  int64
}

var (
	mu    sync.Mutex
	cache = map[cacheKey]*PageMeta{}
)

// Parse reads up to 64 KB of f and extracts page meta, using an in-process
// cache keyed by (path, inode, mtime, size).
func Parse(path string) (*PageMeta, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	ino := inode(fi)
	key := cacheKey{
		path:  path,
		inode: ino,
		mtime: fi.ModTime().UnixNano(),
		size:  fi.Size(),
	}

	mu.Lock()
	if m, ok := cache[key]; ok {
		mu.Unlock()
		return m, nil
	}
	mu.Unlock()

	m, err := parseFile(path)
	if err != nil {
		return nil, err
	}

	mu.Lock()
	cache[key] = m
	mu.Unlock()
	return m, nil
}

// InvalidateCache removes any cached entry for path (all inodes).
func InvalidateCache(path string) {
	mu.Lock()
	defer mu.Unlock()
	for k := range cache {
		if k.path == path {
			delete(cache, k)
		}
	}
}

func parseFile(path string) (*PageMeta, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	buf := make([]byte, readLimit)
	n, err := io.ReadFull(f, buf)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return nil, err
	}
	buf = buf[:n]

	m := &PageMeta{}
	m.Title = extractTitle(buf)
	m.Date = extractMeta(buf, "arch:date")
	m.Summary = extractMeta(buf, "arch:summary")
	tagsStr := extractMeta(buf, "arch:tags")
	if tagsStr != "" {
		for _, tg := range strings.Split(tagsStr, ",") {
			tg = strings.TrimSpace(tg)
			if tg != "" {
				m.Tags = append(m.Tags, tg)
			}
		}
	}
	if m.Title == "" || m.Date == "" || m.Summary == "" {
		m.Missing = true
	}
	return m, nil
}

func extractTitle(buf []byte) string {
	low := bytes.ToLower(buf)
	start := bytes.Index(low, []byte("<title>"))
	if start < 0 {
		return ""
	}
	start += 7
	end := bytes.Index(low[start:], []byte("</title>"))
	if end < 0 {
		return ""
	}
	return strings.TrimSpace(string(buf[start : start+end]))
}

func extractMeta(buf []byte, name string) string {
	low := bytes.ToLower(buf)
	needle := []byte(`name="` + strings.ToLower(name) + `"`)
	idx := bytes.Index(low, needle)
	if idx < 0 {
		return ""
	}
	// find the containing <meta ... > tag by scanning back for < and forward for >
	tagStart := bytes.LastIndex(low[:idx], []byte("<meta"))
	if tagStart < 0 {
		return ""
	}
	tagEnd := bytes.Index(low[tagStart:], []byte(">"))
	if tagEnd < 0 {
		return ""
	}
	tag := buf[tagStart : tagStart+tagEnd+1]
	tagLow := bytes.ToLower(tag)

	// extract content="..."
	ci := bytes.Index(tagLow, []byte(`content="`))
	if ci < 0 {
		return ""
	}
	ci += 9
	ce := bytes.Index(tag[ci:], []byte(`"`))
	if ce < 0 {
		return ""
	}
	return strings.TrimSpace(string(tag[ci : ci+ce]))
}

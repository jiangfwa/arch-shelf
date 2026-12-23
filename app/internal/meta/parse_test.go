package meta

import (
	"os"
	"testing"
	"time"
)

const sampleHTML = `<!doctype html>
<html>
<head>
<meta charset="utf-8">
<title>My Design Title</title>
<meta name="arch:date" content="2026-12-23">
<meta name="arch:summary" content="A test summary.">
<meta name="arch:tags" content="tag1,tag2, tag3">
</head>
<body>hello</body>
</html>`

func writeTmp(t *testing.T, content string) string {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "*.html")
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(content)
	f.Close()
	return f.Name()
}

func TestParse(t *testing.T) {
	path := writeTmp(t, sampleHTML)
	m, err := Parse(path)
	if err != nil {
		t.Fatal(err)
	}
	if m.Title != "My Design Title" {
		t.Errorf("title: got %q", m.Title)
	}
	if m.Date != "2026-12-23" {
		t.Errorf("date: got %q", m.Date)
	}
	if m.Summary != "A test summary." {
		t.Errorf("summary: got %q", m.Summary)
	}
	if len(m.Tags) != 3 || m.Tags[0] != "tag1" || m.Tags[1] != "tag2" || m.Tags[2] != "tag3" {
		t.Errorf("tags: got %v", m.Tags)
	}
	if m.Missing {
		t.Error("Missing should be false")
	}
}

func TestParseMissing(t *testing.T) {
	path := writeTmp(t, "<html><body>no meta</body></html>")
	m, err := Parse(path)
	if err != nil {
		t.Fatal(err)
	}
	if !m.Missing {
		t.Error("Missing should be true when meta absent")
	}
}

func TestCacheInvalidation(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/test.html"

	// Write original
	os.WriteFile(path, []byte(sampleHTML), 0o644)
	m1, _ := Parse(path)
	if m1.Title != "My Design Title" {
		t.Fatal("unexpected title")
	}

	// Overwrite with different content (rename to change inode)
	newContent := `<html><head><title>Updated Title</title>
<meta name="arch:date" content="2026-12-24">
<meta name="arch:summary" content="New summary.">
</head><body/></html>`

	tmp := dir + "/.test.new.tmp"
	os.WriteFile(tmp, []byte(newContent), 0o644)
	os.Rename(tmp, path)

	// Allow time to differ (mod time)
	time.Sleep(10 * time.Millisecond)

	// Cache should detect change via new inode/mtime
	m2, _ := Parse(path)
	if m2.Title != "Updated Title" {
		t.Errorf("after overwrite, expected 'Updated Title', got %q", m2.Title)
	}
}

func TestParseLargeFile(t *testing.T) {
	// Content beyond 64KB should not be read
	const title = "Title In First 64KB"
	content := "<html><head><title>" + title + "</title>"
	// Add meta
	content += `<meta name="arch:date" content="2026-01-01">
<meta name="arch:summary" content="x">
</head><body>`
	// Pad to beyond 64KB
	for len(content) < 70*1024 {
		content += "padding "
	}
	content += "</body></html>"

	path := writeTmp(t, content)
	m, err := Parse(path)
	if err != nil {
		t.Fatal(err)
	}
	if m.Title != title {
		t.Errorf("expected %q, got %q", title, m.Title)
	}
}

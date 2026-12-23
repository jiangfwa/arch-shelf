package ops

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/jiangfwa/arch-shelf/app/internal/backup"
)

func TestVerify(t *testing.T) {
	dir := t.TempDir()
	alice := filepath.Join(dir, "pages", "alice")
	os.MkdirAll(alice, 0o750)
	fsBack, err := backup.NewFSBackend(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	write := func(name, body string) { os.WriteFile(filepath.Join(alice, name), []byte(body), 0o640) }

	seedOSS(t, fsBack, "pages/alice/same.html", "same")
	write("same.html", "same")
	seedOSS(t, fsBack, "pages/alice/diff.html", "oss")
	write("diff.html", "nas")
	seedOSS(t, fsBack, "pages/alice/missing.html", "m")
	seedOSS(t, fsBack, "pages/alice/deleted.html", "d")
	fsBack.DeleteObject(ctx, "pages/alice/deleted.html")
	write("deleted.html", "d") // a deleted page that came back

	rep, err := RunVerify(ctx, newCfg(dir), fsBack)
	if err != nil {
		t.Fatal(err)
	}
	if rep.OK() || rep.Matched != 1 ||
		len(rep.HashDiff) != 1 || rep.HashDiff[0] != "alice/diff.html" ||
		len(rep.MissingNAS) != 1 || rep.MissingNAS[0] != "alice/missing.html" ||
		len(rep.ExtraNAS) != 1 || rep.ExtraNAS[0] != "alice/deleted.html" {
		t.Fatalf("unexpected report: %+v", rep)
	}

	os.Remove(filepath.Join(alice, "deleted.html"))
	write("diff.html", "oss")
	write("missing.html", "m")
	rep, err = RunVerify(ctx, newCfg(dir), fsBack)
	if err != nil || !rep.OK() || rep.Matched != 3 {
		t.Fatalf("want clean report, got %+v err=%v", rep, err)
	}
}

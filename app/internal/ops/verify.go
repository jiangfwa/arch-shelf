package ops

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"

	"github.com/jiangfwa/arch-shelf/app/internal/backup"
	"github.com/jiangfwa/arch-shelf/app/internal/config"
	"github.com/jiangfwa/arch-shelf/app/internal/pathutil"
)

// VerifyReport compares the pages on NAS with the current objects in OSS.
type VerifyReport struct {
	OSSCurrent int      `json:"oss_current"` // current objects in OSS
	NASPages   int      `json:"nas_pages"`   // valid pages on NAS
	Matched    int      `json:"matched"`     // same key, same sha256
	MissingNAS []string `json:"missing_on_nas,omitempty"`
	ExtraNAS   []string `json:"extra_on_nas,omitempty"` // includes deleted pages that came back
	HashDiff   []string `json:"hash_differs,omitempty"`
	OSSNoHash  []string `json:"oss_without_sha256,omitempty"`
	// SkippedKeys are OSS keys that do not map to pages/<user>/<file>.html.
	// They are reported but do not fail verify.
	SkippedKeys []string `json:"skipped_oss_keys,omitempty"`
	// Scope says what "matched" means, so the report is read correctly.
	Scope string `json:"scope"`
}

// OK reports whether NAS and OSS hold exactly the same pages.
func (r VerifyReport) OK() bool {
	return len(r.MissingNAS) == 0 && len(r.ExtraNAS) == 0 && len(r.HashDiff) == 0 && len(r.OSSNoHash) == 0
}

// RunVerify reads only: it never writes NAS or OSS. It is meant for the
// restore drill and for checking a rebuilt volume before traffic goes to it.
func RunVerify(ctx context.Context, cfg *config.Config, back backup.Backend) (VerifyReport, error) {
	rep := VerifyReport{Scope: "NAS file SHA-256 compared with the sha256 metadata on the current OSS object; OSS bytes are not downloaded"}
	objs, err := back.ListObjects(ctx, cfg.OSSPrefix)
	if err != nil {
		return rep, fmt.Errorf("list objects: %w", err)
	}
	local, _, err := localPageMap(cfg.DataDir)
	if err != nil {
		return rep, fmt.Errorf("scan NAS: %w", err)
	}
	rep.NASPages = len(local)
	pagesDir := filepath.Join(cfg.DataDir, "pages")
	seen := map[string]bool{}
	for _, o := range objs {
		relKey, _, _, ok := pathutil.SkipBadKey(o.Key, cfg.OSSPrefix)
		if !ok {
			rep.SkippedKeys = append(rep.SkippedKeys, o.Key)
			continue
		}
		rep.OSSCurrent++
		seen[relKey] = true
		if !local[relKey] {
			rep.MissingNAS = append(rep.MissingNAS, relKey)
			continue
		}
		want, err := headObjectSHA256(ctx, back, o.Key)
		if err != nil {
			return rep, fmt.Errorf("read sha256 %s: %w", o.Key, err)
		}
		if want == "" {
			rep.OSSNoHash = append(rep.OSSNoHash, relKey)
			continue
		}
		got, err := fileSHA256(filepath.Join(pagesDir, relKey))
		if err != nil {
			return rep, fmt.Errorf("hash %s: %w", relKey, err)
		}
		if got != want {
			rep.HashDiff = append(rep.HashDiff, relKey)
			continue
		}
		rep.Matched++
	}
	for k := range local {
		if !seen[k] {
			rep.ExtraNAS = append(rep.ExtraNAS, k)
		}
	}
	sort.Strings(rep.MissingNAS)
	sort.Strings(rep.ExtraNAS)
	sort.Strings(rep.HashDiff)
	sort.Strings(rep.OSSNoHash)
	sort.Strings(rep.SkippedKeys)
	return rep, nil
}

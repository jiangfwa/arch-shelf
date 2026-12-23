// Package index provides helpers shared between reconcile and restore.
package index

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/jiangfwa/arch-shelf/app/internal/api"
)

// LocalPages returns a map of relPath → true for all valid HTML pages under
// dataDir/pages/.
func LocalPages(dataDir string) (map[string]bool, error) {
	pagesDir := filepath.Join(dataDir, "pages")
	result := map[string]bool{}

	users, err := os.ReadDir(pagesDir)
	if err != nil {
		if os.IsNotExist(err) {
			return result, nil
		}
		return nil, err
	}
	for _, u := range users {
		if !u.IsDir() || api.ValidateUser(u.Name()) != nil {
			continue
		}
		files, err := os.ReadDir(filepath.Join(pagesDir, u.Name()))
		if err != nil {
			continue
		}
		for _, f := range files {
			if f.IsDir() || strings.HasPrefix(f.Name(), ".") {
				continue
			}
			if api.ValidateFile(f.Name()) != nil {
				continue
			}
			result[u.Name()+"/"+f.Name()] = true
		}
	}
	return result, nil
}

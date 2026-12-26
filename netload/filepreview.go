package netload

import (
	"context"
	"net/url"
	"path/filepath"
	"strings"
)

// Only for top-level local files. OS MIME databases disagree on source
// extensions, and a leading HTML tag must not turn a README into a site.
func sourceFile(p string) bool {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".markdown", ".md", ".go", ".ts", ".tsx", ".jsx", ".py", ".rs", ".c", ".h", ".cc", ".cpp", ".hpp", ".java", ".kt", ".kts", ".swift", ".rb", ".sh", ".bash", ".zsh", ".yaml", ".yml", ".toml", ".ini", ".sql", ".patch", ".diff", ".cs", ".dart", ".scala", ".php", ".pl", ".r", ".log":
		return true
	}
	return false
}

type siblingKey struct{}

// WithSiblingImages restricts local subresources to sibling images.
// Check the resolved target just before the no-follow open too.
func WithSiblingImages(ctx context.Context, source *url.URL) context.Context {
	return context.WithValue(ctx, siblingKey{}, source)
}

func siblingFile(source *url.URL, p, real string) bool {
	src, err := filePath(source)
	if err != nil || real == "" || filepath.Dir(src) != filepath.Dir(p) {
		return false
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(src))
	return err == nil && filepath.Dir(real) == dir
}

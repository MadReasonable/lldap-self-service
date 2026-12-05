package signup

import (
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/MadReasonable/lldap-self-service/internal/config"
)

// assetTypes is the Content-Type sent for a file in the assets directory,
// by the file name's ending: stylesheets, images and fonts, which are what
// a page can load. The service carries the list because its image has no
// system list of types for Go to read. A file with another ending is sent
// as bytes to download, which a browser shows as nothing.
var assetTypes = map[string]string{
	".css":   "text/css; charset=utf-8",
	".svg":   "image/svg+xml",
	".png":   "image/png",
	".jpg":   "image/jpeg",
	".jpeg":  "image/jpeg",
	".gif":   "image/gif",
	".webp":  "image/webp",
	".avif":  "image/avif",
	".ico":   "image/x-icon",
	".woff2": "font/woff2",
	".woff":  "font/woff",
	".ttf":   "font/ttf",
	".otf":   "font/otf",
}

// assetPolicy is the Content-Security-Policy of every file served from the
// assets directory. The files share the form's address, so one opened as a
// page of its own, an SVG for example, must not be able to run a script
// there or load anything; it does not affect a file a page loads as an
// image, a font or a stylesheet.
const assetPolicy = "default-src 'none'; style-src 'unsafe-inline'; sandbox"

// checkAssets fails if the config names an assets directory that is not
// one. It is a wrong config, like a missing certificate, not something
// that may come up later, so it stops a start.
func checkAssets(cfg *config.Config) error {
	dir := cfg.Page.Assets.Directory
	if dir == "" {
		return nil
	}
	info, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("page.assets.directory: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("page.assets.directory: '%s' is not a directory", dir)
	}
	return nil
}

// asset serves one file from the assets directory. The file is read on
// each request, so a changed file needs no reload. Only regular files are
// served, so a directory is never listed, and a name with a segment that
// starts with a dot gets a 404, which keeps an editor's swap file or a
// .git directory left there private. os.OpenInRoot refuses a name, or a
// link in the directory, that leads outside it.
func (s *Signup) asset(w http.ResponseWriter, r *http.Request) {
	assets := s.cfg.Page.Assets
	name := strings.TrimPrefix(r.URL.Path, assets.URLPath+"/")
	if name == "" || strings.HasPrefix(name, ".") || strings.Contains(name, "/.") {
		http.NotFound(w, r)
		return
	}
	f, err := os.OpenInRoot(assets.Directory, filepath.FromSlash(name))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	contentType, known := assetTypes[strings.ToLower(path.Ext(name))]
	if !known {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	// nosniff keeps a browser from deciding a file is something its
	// ending does not say, such as a script.
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", assetPolicy)
	http.ServeContent(w, r, "", info.ModTime(), f)
}

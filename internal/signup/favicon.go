package signup

import (
	"bytes"
	"fmt"
	"net/http"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/MadReasonable/lldap-self-service/internal/config"
)

// faviconPath is where the service serves the icon. The pages link to it
// relatively, so behind a proxy at a path the link follows the pages, and
// at the root of a host it is the address a browser or a bookmark tool
// asks for when a page names no icon.
const faviconPath = "/favicon.ico"

// favicon is the icon page.favicon names, read when the instance is built.
type favicon struct {
	data        []byte
	contentType string
	modified    time.Time
	// sizes is the value of the link's sizes attribute, "" for none.
	sizes string
}

// loadFavicon reads the file page.favicon names, or returns nil if the
// config names none. The file is served at faviconPath whatever its name,
// and a browser goes by the type the service sends, not by the address,
// so any image the assets directory would serve can be the icon.
func loadFavicon(cfg *config.Config) (*favicon, error) {
	if len(cfg.Page.Favicon) == 0 {
		return nil, nil
	}
	// The config allows one icon for now.
	icon := cfg.Page.Favicon[0]
	contentType := assetTypes[strings.ToLower(path.Ext(icon.File))]
	if !strings.HasPrefix(contentType, "image/") {
		return nil, fmt.Errorf("page.favicon entry 1: '%s' is not an image the service serves; use a file ending in %s", icon.File, strings.Join(imageEndings(), ", "))
	}
	info, err := os.Stat(icon.File)
	if err != nil {
		return nil, fmt.Errorf("page.favicon entry 1: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("page.favicon entry 1: '%s' is not a file", icon.File)
	}
	data, err := os.ReadFile(icon.File)
	if err != nil {
		return nil, fmt.Errorf("page.favicon entry 1: %w", err)
	}
	return &favicon{data: data, contentType: contentType, modified: info.ModTime(), sizes: strings.Join(icon.Sizes, " ")}, nil
}

// imageEndings lists the endings of the images in assetTypes, sorted, for
// the error that names them.
func imageEndings() []string {
	var endings []string
	for ending, contentType := range assetTypes {
		if strings.HasPrefix(contentType, "image/") {
			endings = append(endings, ending)
		}
	}
	slices.Sort(endings)
	return endings
}

// serveFavicon serves the icon with the headers of a file from the assets
// directory, since a browser may open it as a page of its own.
func (s *Signup) serveFavicon(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", s.favicon.contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", assetPolicy)
	http.ServeContent(w, r, "", s.favicon.modified, bytes.NewReader(s.favicon.data))
}

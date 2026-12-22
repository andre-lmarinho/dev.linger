package tray

import (
	"embed"
	"os"
	"path/filepath"
	"strconv"
)

type pixmap struct {
	Width, Height int32
	Data          []byte
}

//go:embed icons/*.svg
var icons embed.FS

func iconName(active bool) string {
	if active {
		return "devlinger-active-symbolic"
	}
	return "devlinger-idle-symbolic"
}

// Without an index.theme, hosts that search only IconThemePath (GNOME's
// AppIndicator extension) skip hicolor/scalable/status and fall back to
// IconPixmap.
const iconThemeIndex = `[Icon Theme]
Name=Hicolor
Comment=DevLinger tray icons
Directories=scalable/status

[scalable/status]
Size=16
MinSize=8
MaxSize=512
Type=Scalable
Context=Status
`

// Tray hosts load icons by name from a theme path, so they must be on disk.
func writeIcons() (string, error) {
	base := os.Getenv("XDG_RUNTIME_DIR")
	if base == "" {
		base = filepath.Join(os.TempDir(), "devlinger-"+strconv.Itoa(os.Getuid()))
	}
	root := filepath.Join(base, "devlinger", "icons")
	dir := filepath.Join(root, "hicolor", "scalable", "status")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	entries, err := icons.ReadDir("icons")
	if err != nil {
		return "", err
	}
	for _, e := range entries {
		data, err := icons.ReadFile("icons/" + e.Name())
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(filepath.Join(dir, e.Name()), data, 0o600); err != nil {
			return "", err
		}
	}
	index := filepath.Join(root, "hicolor", "index.theme")
	if err := os.WriteFile(index, []byte(iconThemeIndex), 0o600); err != nil {
		return "", err
	}
	return root, nil
}

func trayIcon(active bool) []pixmap {
	icon := make([]byte, 16*16*4)
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			if x >= 2 && x <= 13 && y >= 3 && y <= 12 {
				i := (y*16 + x) * 4
				icon[i], icon[i+1], icon[i+2], icon[i+3] = 255, 62, 185, 155
				if !active {
					icon[i], icon[i+1], icon[i+2], icon[i+3] = 160, 140, 140, 140
				}
				if y == 6 || y == 9 {
					icon[i+1], icon[i+2], icon[i+3] = 235, 255, 250
				}
			}
		}
	}
	return []pixmap{{16, 16, icon}}
}

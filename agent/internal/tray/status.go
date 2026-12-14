package tray

import "image/color"

// statusLabel maps an app status (setup|connecting|connected|offline|replaced|unauthorized|paused) to
// the menu text. "unauthorized" means the app is registering again, so it reads as connecting.
func statusLabel(status string) string {
	switch status {
	case "connected":
		return "Bağlı"
	case "offline":
		return "Çevrimdışı"
	case "paused":
		return "Duraklatıldı"
	case "setup":
		return "Kurulum bekleniyor"
	case "replaced":
		return "Başka yerde açıldı"
	case "unauthorized":
		return "Bağlanıyor…"
	default:
		return "Bağlanıyor…"
	}
}

// statusColor maps an app status to the icon colour.
func statusColor(status string) color.RGBA {
	switch status {
	case "connected":
		return Green
	case "offline", "replaced":
		return Grey
	default:
		return Amber
	}
}

package tray

import "image/color"

// statusLabel maps an app status (connecting|connected|offline|replaced|paused) to the menu text.
func statusLabel(status string) string {
	switch status {
	case "connected":
		return "Bağlı"
	case "offline":
		return "Çevrimdışı"
	case "paused":
		return "Duraklatıldı"
	case "replaced":
		return "Başka yerde açıldı"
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

package storage

import "strings"

func IsAdultBouquet(b Bouquet) bool {
	return IsAdultBouquetName(b.Name, b.URLName)
}

func IsAdultBouquetName(name, urlName string) bool {
	raw := strings.ToLower(strings.TrimSpace(name) + " " + strings.TrimSpace(urlName))
	var b strings.Builder
	for _, r := range raw {
		if r == ' ' || r == '-' || r == '_' {
			continue
		}
		b.WriteRune(r)
	}
	compact := b.String()
	if compact == "" {
		return false
	}
	return strings.Contains(compact, "xxx") ||
		strings.Contains(compact, "adult") ||
		strings.Contains(compact, "+18") ||
		strings.Contains(compact, "18+")
}

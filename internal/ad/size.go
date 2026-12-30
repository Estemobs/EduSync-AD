package ad

import (
	"fmt"
	"strings"
)

// FormateTaille formate une taille en octets de façon lisible.
func FormateTaille(octets int64) string {
	const (
		ko  = 1024
		mo  = ko * 1024
		go_ = mo * 1024
		to  = go_ * 1024
	)
	var valeur string
	switch {
	case octets >= to:
		valeur = fmt.Sprintf("%.2f To", float64(octets)/float64(to))
	case octets >= go_:
		valeur = fmt.Sprintf("%.2f Go", float64(octets)/float64(go_))
	case octets >= mo:
		valeur = fmt.Sprintf("%.2f Mo", float64(octets)/float64(mo))
	case octets >= ko:
		valeur = fmt.Sprintf("%.2f Ko", float64(octets)/float64(ko))
	default:
		valeur = fmt.Sprintf("%d o", octets)
	}
	return strings.ReplaceAll(valeur, ".", ",")
}

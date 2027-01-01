package ad

import "fmt"

// FormateTaille formats a size in bytes in a readable way.
func FormateTaille(octets int64) string {
	const (
		ko  = 1024
		mo  = ko * 1024
		go_ = mo * 1024
		to  = go_ * 1024
	)
	switch {
	case octets >= to:
		return fmt.Sprintf("%.2f TB", float64(octets)/float64(to))
	case octets >= go_:
		return fmt.Sprintf("%.2f GB", float64(octets)/float64(go_))
	case octets >= mo:
		return fmt.Sprintf("%.2f MB", float64(octets)/float64(mo))
	case octets >= ko:
		return fmt.Sprintf("%.2f KB", float64(octets)/float64(ko))
	default:
		return fmt.Sprintf("%d B", octets)
	}
}

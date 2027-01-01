// Package web holds the graphical interface of EduSync-AD, embedded in
// the binary through //go:embed (no external file to distribute).
//
// Technology choices:
//   - HTMX 2 for the server exchanges (the AI generates HTML, no JS components);
//   - Alpine.js for the minimal client state (theme, language);
//   - Tailwind CSS compiled once then versioned (no mandatory build
//     at installation, see "web:css" in the Taskfile).
package web

import "embed"

// FS groups the templates and the static assets.
//
//go:embed templates static
var FS embed.FS

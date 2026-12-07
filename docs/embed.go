// Package docs holds Keel's documentation as markdown. keel docs prints it, and the web
// build (make docs) renders it into HTML pages.
package docs

import "embed"

//go:embed *.md
var FS embed.FS

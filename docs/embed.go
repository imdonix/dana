// Package docs embeds the agent-facing Markdown documentation and examples.
package docs

import "embed"

// FS contains llms.txt, the Markdown guides, and examples/.
//
//go:embed *.md llms.txt examples
var FS embed.FS

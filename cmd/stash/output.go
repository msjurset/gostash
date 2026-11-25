package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"github.com/charmbracelet/glamour"
	"github.com/msjurset/gostash/internal/extract"
	"github.com/msjurset/gostash/internal/model"
	"golang.org/x/term"
)

// Lazy-initialized terminal markdown renderer. Lets `stash show`
// emit ANSI-styled bold / headings / lists for Notes (and other
// markdown-shaped fields) when stdout is a TTY — matches what
// the user's fzf preview pane is, but without depending on a
// per-file-extension renderer dispatcher.
var (
	mdRendererOnce sync.Once
	mdRenderer     *glamour.TermRenderer
	mdRendererErr  error
)

func markdownRenderer() (*glamour.TermRenderer, error) {
	mdRendererOnce.Do(func() {
		mdRenderer, mdRendererErr = glamour.NewTermRenderer(
			glamour.WithStandardStyle("dark"),
			glamour.WithWordWrap(80),
		)
	})
	return mdRenderer, mdRendererErr
}

// renderMarkdown returns an ANSI-formatted version of `md` when
// stdout is a terminal (or STASH_FORCE_MD is set), or the raw
// input when not. STASH_NO_MD disables rendering even on TTYs —
// for users whose existing wrappers do their own pass.
func renderMarkdown(md string) string {
	if md == "" || !isStdoutTerminal() {
		return md
	}
	r, err := markdownRenderer()
	if err != nil || r == nil {
		return md
	}
	out, err := r.Render(md)
	if err != nil {
		return md
	}
	return strings.TrimRight(out, "\n")
}

func isStdoutTerminal() bool {
	if os.Getenv("STASH_FORCE_MD") != "" {
		return true
	}
	if os.Getenv("STASH_NO_MD") != "" {
		return false
	}
	return term.IsTerminal(int(os.Stdout.Fd()))
}

func previewWidth() int {
	if cols := os.Getenv("FZF_PREVIEW_COLUMNS"); cols != "" {
		if n, err := strconv.Atoi(cols); err == nil && n > 30 {
			return n - 2
		}
	}
	if w, _, err := term.GetSize(int(os.Stdout.Fd())); err == nil && w > 30 {
		if w > 96 {
			return 92
		}
		return w - 2
	}
	return 76
}

func printJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.Encode(v)
}

// printJSONSlice emits a slice as JSON, normalizing a nil slice to
// `[]` instead of the default Go-marshaled `null`. Required for any
// command whose consumers (Mac app, Android app) decode the output
// as a non-optional array — `null` trips strict decoders.
func printJSONSlice[T any](items []T) {
	if items == nil {
		items = []T{}
	}
	printJSON(items)
}

func printItems(items []model.Item) {
	if flagJSON {
		if items == nil {
			items = []model.Item{}
		}
		printJSON(items)
		return
	}
	if len(items) == 0 {
		fmt.Println("No items found.")
		return
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tTYPE\tTITLE\tTAGS\tCREATED")
	for _, item := range items {
		tags := tagNames(item.Tags)
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n",
			shortID(item.ID),
			item.Type.Display(),
			truncate(item.Title, 50),
			tags,
			relTime(item.CreatedAt),
		)
	}
	w.Flush()
}

func printItem(item *model.Item, storePath ...string) {
	if flagJSON {
		printJSON(item)
		return
	}

	fmt.Printf("ID:          %s\n", item.ID)
	fmt.Printf("Type:        %s\n", item.Type.Display())
	fmt.Printf("Title:       %s\n", item.Title)
	if item.URL != "" {
		fmt.Printf("URL:         %s\n", item.URL)
	}
	if item.Notes != "" {
		// Render Notes as markdown when stdout is a terminal.
		// Heuristic: most user notes are markdown-shaped (### Headings,
		// **bold**, bullet lists) but it doesn't hurt for plain text
		// either. Set STASH_NO_MD=1 to disable.
		rendered := renderMarkdown(item.Notes)
		if strings.Contains(rendered, "\n") {
			fmt.Printf("Notes:\n%s\n", rendered)
		} else {
			fmt.Printf("Notes:       %s\n", rendered)
		}
	}
	if item.MimeType != "" {
		fmt.Printf("MIME:        %s\n", item.MimeType)
	}
	if lang := item.Language(); lang != "" {
		fmt.Printf("Language:    %s\n", lang)
	}
	if item.FileSize > 0 {
		fmt.Printf("Size:        %s\n", humanSize(item.FileSize))
	}
	if item.SourcePath != "" {
		fmt.Printf("Source:      %s\n", item.SourcePath)
	}
	if len(item.Tags) > 0 {
		fmt.Printf("Tags:        %s\n", tagNames(item.Tags))
	}
	if len(item.Collections) > 0 {
		names := make([]string, len(item.Collections))
		for i, c := range item.Collections {
			names[i] = c.Name
		}
		fmt.Printf("Collections: %s\n", strings.Join(names, ", "))
	}
	if len(item.Links) > 0 {
		fmt.Println("Links:")
		for _, lk := range item.Links {
			arrow := "\u2194" // ↔
			switch lk.Direction {
			case "outgoing":
				arrow = "\u2192" // →
			case "incoming":
				arrow = "\u2190" // ←
			}
			label := ""
			if lk.Label != "" {
				label = " (" + lk.Label + ")"
			}
			fmt.Printf("  %s [%s] %-7s %s%s\n", arrow, shortID(lk.ItemID), lk.Type, lk.Title, label)
		}
	}
	fmt.Printf("Created:     %s\n", item.CreatedAt.Format(time.RFC3339))
	fmt.Printf("Updated:     %s\n", item.UpdatedAt.Format(time.RFC3339))

	var archivePath string
	if len(storePath) > 0 {
		archivePath = storePath[0]
	}
	if rec := model.ExtractOrLoadRecipe(item, archivePath); rec != nil {
		fmt.Printf("\n%s\n", rec.FormatRecipeCardANSI(previewWidth()))
	}

	// Show archive contents tree for archive MIME types
	if isArchiveMIME(item.MimeType) && len(storePath) > 0 && storePath[0] != "" {
		entries, err := extract.ListArchiveFile(storePath[0], item.MimeType)
		if err == nil && len(entries) > 0 {
			fmt.Printf("\n--- Archive Contents ---\n%s", extract.FormatTree(entries))
		}
	}

	if item.ExtractedText != "" && !isArchiveMIME(item.MimeType) {
		fmt.Printf("\n--- Extracted Text ---\n%s\n", truncate(item.ExtractedText, 500))
	}
}

func isArchiveMIME(mimeType string) bool {
	return strings.Contains(mimeType, "gzip") ||
		strings.Contains(mimeType, "tar") ||
		strings.Contains(mimeType, "zip")
}

func printTags(tags []model.Tag) {
	if flagJSON {
		if tags == nil {
			tags = []model.Tag{}
		}
		printJSON(tags)
		return
	}
	if len(tags) == 0 {
		fmt.Println("No tags found.")
		return
	}
	for _, t := range tags {
		fmt.Println(t.Name)
	}
}

func printTagGraph(graph *model.TagGraph) {
	if flagJSON {
		printJSON(graph)
		return
	}
	if len(graph.Edges) == 0 {
		fmt.Println("No tag connections found.")
		return
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "TAG A\tTAG B\tWEIGHT")
	for _, e := range graph.Edges {
		fmt.Fprintf(w, "%s\t%s\t%d\n", e.TagA, e.TagB, e.Weight)
	}
	w.Flush()
}

func printCollections(cols []model.Collection) {
	if flagJSON {
		if cols == nil {
			cols = []model.Collection{}
		}
		printJSON(cols)
		return
	}
	if len(cols) == 0 {
		fmt.Println("No collections found.")
		return
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tDESCRIPTION")
	for _, c := range cols {
		fmt.Fprintf(w, "%s\t%s\n", c.Name, truncate(c.Description, 60))
	}
	w.Flush()
}

func shortID(id string) string {
	if len(id) > 10 {
		return id[:10]
	}
	return id
}

func truncate(s string, max int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > max {
		return s[:max-3] + "..."
	}
	return s
}

func tagNames(tags []model.Tag) string {
	names := make([]string, len(tags))
	for i, t := range tags {
		names[i] = t.Name
	}
	return strings.Join(names, ", ")
}

func relTime(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 7*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	default:
		return t.Format("2006-01-02")
	}
}

func humanSize(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "KMGTPE"[exp])
}

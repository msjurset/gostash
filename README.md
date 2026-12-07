# stash

A personal knowledge vault for the command line. Capture URLs, text snippets, files, directories, images, and emails — then search across everything with full-text search.

## Features

- **Capture anything** — URLs (with automatic title/content extraction), text from stdin, local files, directories (auto-archived as tar.gz), images, `.eml` emails
- **Fetch files from a URL** — `stash fetch-url` walks a page for image / file links, lets you `--pick` the ones to keep, optionally cross-links them with the source page, and `--archive`s the source as a one-shot snapshot. Same path the Mac picker and Chrome extension drive
- **Bookmark import** — Native readers for Chrome / Edge / Brave / Arc / Vivaldi / Opera / Chromium (shared JSON format), Firefox (`places.sqlite`), Safari (binary `Bookmarks.plist`, needs Full Disk Access), plus generic Netscape HTML, Pocket export, Pinterest data-download CSV, and Raindrop.io CSV. `--dry-run --json` previews the full tree; `stash import apply` consumes a curated manifest from stdin for the Mac importer's review-then-pick UX
- **Browser history import** — `stash import history <browser> --since N` reads the local history DB for any of the above browsers, returning recent visits as candidate items with epoch math handled per-browser (Chromium µs since Windows epoch, Firefox µs since Unix, Safari CFAbsoluteTime). Opens read-only / immutable so it's safe to run while the browser is open
- **Archive export / import** — `stash export` packages items into a zip with a versioned manifest (`--all`, `--tag`, `--collection`, or `-` for stdin IDs); `stash import archive` round-trips them back with a conflict policy
- **Full-text search** — SQLite FTS5-powered search with partial word matching
- **Tags & collections** — Organize items with tags and named collections
- **Item linking** — Create labeled relationships between items
- **Content extraction** — Automatically extracts searchable text from HTML, PDF, DOCX, images, and email messages. Support for AI-powered video transcription (multimodal Title + Notes + Transcript) with local audio-only "lite" mode, structured Recipe extraction from web pages, markdown/notes, and printed cookbook/magazine photo captures (`stash cook <id>` or `c` in the TUI launches the interactive Cooking Assistant Wizard), and structured Nature Atlas metadata extraction (biogeography, 12-month seasonality, safety/edibility, and morphology) for natural specimens. Email bodies are charset-aware (Windows-1252, ISO-8859-1, etc. transcoded to UTF-8) and HTML / plain-text bullet lists are normalized to standard Markdown.
- **Phone & Tablet Handoff** — `stash serve` provides real-time SSE handoff streaming (`/api/v1/handoff/stream`), connected device target discovery (`/api/v1/handoff/targets`), QR reader links, and Home Assistant mobile push notifications for beaming recipes straight to a phone or kitchen tablet.

- **Streaming health check** — `stash check --stream` emits newline-delimited JSON events as broken-URL / missing-file / duplicate findings arrive, for progressive UI rendering
- **Interactive TUI** — Browse, search, link, and delete with a terminal UI built on [Bubbletea](https://github.com/charmbracelet/bubbletea), with ASCII art image preview and built-in file browser for batch stashing
- **Configurable** — TOML config file at `~/.config/stash/config.toml`
- **JSON output** — Script-friendly `--json` flag on all commands
- **Shell completions** — Bash and Zsh

## Install

### Homebrew

```sh
brew install msjurset/tap/gostash
```

This installs the binary, man page, and shell completions.

### From source

```sh
go install github.com/msjurset/gostash/cmd/stash@latest
```

### Build locally

```sh
git clone https://github.com/msjurset/gostash.git
cd gostash
make deploy
```

## Usage

Running `stash` with no arguments launches the interactive TUI.

```sh
# Launch TUI
stash

# Save a URL
stash add https://example.com -T bookmark,reading

# Save text from stdin
echo "quick note" | stash add - -t "My Note"

# Save a file
stash add report.pdf -T work,reports

# Save a directory (archived as tar.gz)
stash add ./my-project/ -T code

# Save and delete the source file
stash add report.pdf -d

# Save an email
stash add message.eml -T inbox

# Search everything
stash search "database migration"

# List recent items
stash list --tag reading --limit 10

# Interactive TUI (explicit)
stash ui
```

### Commands

| Command | Description |
|---------|-------------|
| `add <url\|file\|dir\|->` | Capture a URL, file, directory, or stdin snippet |
| `list` | List stashed items with optional filters |
| `search <query>` | Full-text search across all content |
| `show <id>` | Display item details |
| `edit <id>` | Edit title, notes, or tags |
| `delete <id>` | Remove an item |
| `open <id>` | Open in default application |
| `cook <id>` | Launch the interactive Cooking Assistant Wizard for a recipe item |
| `link <id1> <id2>` | Create a link between two items |
| `unlink <id1> <id2>` | Remove a link between two items |
| `tag list` | List all tags (with item counts) |
| `tag rename <old> <new>` | Rename a tag |
| `tag graph` | Show tag co-occurrence graph data |
| `import bookmarks <file>` | Import Chrome/Firefox bookmarks HTML |
| `collection list` | List collections |
| `collection create <name>` | Create a collection |
| `collection show <name>` | Show items in a collection |
| `collection delete <name>` | Delete a collection |
| `check` | Scan for broken URLs, missing files, orphaned files, and duplicates |
| `stats` | Show counts, top tags, monthly growth, and storage usage |
| `refresh <id>` | Re-fetch URL content for an existing item |
| `backup` / `restore <path>` | Snapshot or restore the stash database and content |
| `ui` | Launch interactive TUI |

### Flags

- `--json` — Output as JSON
- `--db <path>` — Custom database path
- `-T <tags>` — Comma-separated tags (on `add`)
- `-t <title>` — Custom title (on `add`)
- `-n <note>` — Add a note (on `add`/`edit`)
- `-c <collection>` — Add to collection (on `add`)
- `--type <type>` — Force item type: `link`, `snippet`, `file`, `image`, `email` (on `add`)
- `--transcribe` — Transcribe video using Gemini (adds `needs-identify` tag) (on `add`)
- `-d` / `--delete` — Delete source file/directory after successful stash (on `add`)
- `--metadata <json>` — Merge JSON metadata into `item.metadata` (on `edit`)
- `--ask-ai` / `--ask-question <text>` — Ask an AI follow-up question and append the answer to notes, auto-updating the title when an identification is corrected (on `edit`)
- `--location <lat,lon>` / `--clear-location` — Set or clear item geolocation (on `edit`)
- `-l <label>` / `--label` — Link label (on `link`)
- `--directed` — Create a directed link (on `link`)

### TUI Keys

| Key | Action |
|-----|--------|
| `/` | Search (supports `tag:name` filter syntax) |
| `1`–`5` | Filter by type (urls, snippets, files, images, emails) |
| `j`/`k` or arrows | Navigate |
| `enter` | View detail |
| `b` | File browser — browse, select, and stash files |
| `g` | Tag graph — browse tag connections |
| `o` | Open item externally |
| `d` | Delete item (with confirmation) |
| `l` | Link to another item |
| `u` | Unlink an item |
| `r` | Refresh |
| `?` | Help overlay |
| `q` | Quit / back |
| `ctrl+c` | Force quit |
| `ctrl+l` | Clear search |

## Organizing: Tags vs Collections vs Links

Stash offers three ways to organize items, each serving a different purpose:

### Tags — *What is it about?*

Flat labels describing the content's topic or nature. An item can have many tags. Use tags for filtering, searching, and cross-cutting categories.

Example: an article about Go web servers might have `go`, `programming`, `web`.

### Collections — *Where does it belong?*

Named groups, like folders or projects. An item belongs to one collection (or none). Use collections for grouping items by purpose, project, or workflow.

Example: "Job Search", "Home Renovation", "Q2 Research".

### Links — *How does it relate to other items?*

Direct relationships between specific items. Bidirectional or directed, with optional labels. Use links for connecting a source to its reference, or grouping related items that aren't topically similar.

Example: linking a PDF resume to the job posting URL it was submitted for, or linking a recipe to the photo of the result.

### In practice

- **Tags** answer "show me everything about X"
- **Collections** answer "show me everything for project Y"
- **Links** answer "what's connected to this specific item?"
- **Tag graph** (`g` in TUI, or Tag Graph in the Mac app sidebar) reveals how your topics cluster — tags that frequently co-occur show your knowledge areas and how they overlap.

## Configuration

Config file: `~/.config/stash/config.toml`

```toml
data_dir     = "~/.stash"
db_path      = "~/.stash/stash.db"
files_dir    = "~/.stash/files"
image_viewer = ""  # custom image viewer command (optional)
```

Precedence: CLI flags > `STASH_DIR` env var > config file > defaults.

## Storage

Data lives in `~/.stash/` by default:

- `stash.db` — SQLite database with FTS5
- `files/` — Content-addressable file store (SHA-256)

## Shell Completions

```sh
# Install via make
make install-completion

# Or source manually
source completions/stash.bash    # bash
source completions/stash.zsh     # zsh
```

## License

[MIT](LICENSE)

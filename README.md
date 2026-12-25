# Oku

<p align="center">
  <img src="docs/assets/mascot-page-spirit.png" width="220" alt="Oku mascot: an ivory origami page spirit with vermilion folds">
</p>

[![Release](https://img.shields.io/github/v/release/Kameleon21/oku?style=flat)](https://github.com/Kameleon21/oku/releases/latest)
[![Stars](https://img.shields.io/github/stars/Kameleon21/oku?style=flat)](https://github.com/Kameleon21/oku/stargazers)
[![Contributors](https://img.shields.io/github/contributors/Kameleon21/oku?style=flat)](https://github.com/Kameleon21/oku/graphs/contributors)

Your [Hardcover](https://hardcover.app) library in your terminal. Browse your shelves, find your next book, and track your reading with a keyboard-driven dashboard or quick CLI commands.

![Oku TUI in the oku theme: finish estimates for each book, the reading goal's pace in Stats, then oku-light and Nord previewed and applied in the built-in theme picker](oku-demo.gif)

*The recording uses fictional books and sample reading data. [Recording instructions](docs/demo/README.md).*

## Install and run

On macOS, install with Homebrew:

```sh
brew tap Kameleon21/oku
brew install --cask oku
```

For Linux and Windows, download and extract a prebuilt archive from
[GitHub Releases](https://github.com/Kameleon21/oku/releases/latest) and add the
`oku` binary (`oku.exe` on Windows) to your `PATH`.

Alternatively, install from source with **Go 1.25.7 or later**:

```sh
go install github.com/Kameleon21/oku/cmd/oku@latest
```

Make sure Go's binary directory (usually `~/go/bin`) is on your `PATH`.
Run `oku --version` to check your version.

### Connect Hardcover

Create an account at [hardcover.app](https://hardcover.app), then sign in:

```sh
oku auth login  # Sign in via your browser
oku sync        # Pull your library into the local cache
oku             # Launch the dashboard
```

`oku auth login` opens Hardcover in your browser to approve access, then stores
the resulting token in your system keychain; it's refreshed automatically as
needed. Run `oku auth status` to check who you're signed in as, how, and
whether any permission oku needs is missing, and `oku auth logout` to sign out
and revoke it. If Hardcover grants fewer permissions than oku asks for, login
says which features won't work; the rest of oku keeps working.

No browser handy (e.g. over SSH)? Run `oku auth set-token` instead: it prints
a link to Hardcover's "New API Key" form with the scopes oku needs already
checked, so you just name the key and paste it in. `HARDCOVER_TOKEN` also
works as an env var and takes priority over any saved token.

## Everyday use

Browse reading lists, search by book, author, or genre, and update your progress
without leaving the terminal. The dashboard also shows your Hardcover reading
goal, yearly summary, activity heatmap, ratings, and genre breakdowns.

Oku also forecasts from your pace. Each book you're reading gets a finish
estimate (`30 pages/day · ~3 days left (≈ Thursday)`), and your goal shows how
far ahead or behind schedule you are and what it takes from here
(`2 books behind · 1.4 books a week gets you to 24`). Both appear in Stats and
in `oku stats`; `oku stats --json` includes them as `GoalPace` and `Reading`.
The pace counts from the day a read started, so a book needs a start date and a
page count to get an estimate.

```sh
oku reading                          # Currently reading
oku finished                         # Finished books
oku search "Ursula K. Le Guin" --mode author
oku update --book 123 --page +10      # Add 10 pages to a book's progress
oku stats                            # Reading stats and activity heatmap
oku sync                             # Refresh cached Hardcover data
```

Replace `123` with a book ID from your library. You can omit `--book` when there
is exactly one active book. `--page` accepts an absolute page number or a relative
change such as `+10` or `-5`.

Use `--json` on commands that support structured output, such as
`oku reading --json`. Set `--view compact|default|verbose` to adjust output
density. Run `oku --help` or `oku <command> --help` for all commands and flags.

### Dashboard controls

Launch with `oku` or `oku tui`. The dashboard has five tabs — Reading, Oku,
Search, Stats and Timer — named in the strip along the top. Navigation uses
vim-style keys; arrow keys also work.

| Key | What it does |
| --- | --- |
| `1`–`5` | Jump to a tab |
| `h` / `l` | Previous / next tab |
| `Tab` / `Shift+Tab` | Previous / next tab |
| `j` / `k` | Navigate lists, scroll the detail pane and the stats page |
| `Enter` | Open the selection in the detail pane (`Esc` goes back) |
| `+` / `-` | Quick page update |
| `u` | Set an exact page |
| `U` | Undo the last change while its toast is visible |
| `/` | Search |
| `Ctrl+T` / `m` | Cycle the search mode: Title, Author, Genre |
| `?` / `q` | Help / quit |

On a terminal at least 100 columns wide the detail pane sits beside the list;
below that `Enter` opens it in place of the list. In the Search tab `Enter`
opens a result the same way, and `a` adds it to Reading. Press `?` for every
control the focused tab understands.

In **Stats**, press `b` to browse the books behind this year's finished count,
newest completion first. Rereads appear separately, matching the stats total.
Use `j`/`k` to select a book and `Enter` for its details. Press `n` to write or
edit a **private note stored only on this device**, or `v` to save a rating and
review to **Hardcover**. `Ctrl+S` saves either form; `Esc` cancels. From details,
`Esc` returns to the finished list; another `Esc` returns to the stats charts.
Private notes work offline and survive library syncs; they are not uploaded to
Hardcover. The existing `n` note/quote action on Reading and Oku remains a
Hardcover journal entry using your account's privacy setting.

The Search tab has two states and no modes. `/` puts the cursor in the query,
where every key is a character — `Ctrl+T` cycles Title/Author/Genre, `Enter`
searches, `Esc` goes back to the tab you came from. `Esc` or `i` over the
results puts it back in the query; there `m` cycles the mode and `j`/`k`,
`Enter` and `a` work as they do in the other lists.

### Journals, goals, discovery and library transfer

Write notes and quotes with `oku note` / `oku quote`, edit reading goals with
`oku goals set`, inspect rich book details with `oku book`, discover books with
`oku trending`, and transfer your library with `oku export` / `oku import`.
Imports preview changes by default, including Goodreads CSV matching by ISBN.

In the dashboard: **n** opens a note/quote editor, **p** pauses a book, **P** toggles
Reading's paused shelf, **J/K** reorder the Oku queue, **R** refreshes that queue,
and **Ctrl+D** in the Search input (**Shift+D** in results) loads trending books.
Enter loads rich details and your journal.

See [reader tools](docs/reader-features.md) for commands, privacy, ranking and import behavior.

### Reading timer

Track time spent reading with local sessions:

```sh
oku timer start     # Choose a currently reading book
oku timer status    # Check elapsed time
oku timer stop      # Save the session
oku timer stats     # Review reading time
```

Timer sessions are stored locally, separately from your Hardcover reading stats.

### Shell prompt and tmux

`oku line` prints the book you worked on most recently as one line, such as
`📖 Dune 62% +1` (`+1` counts your other books in progress). Long titles are cut
at 24 columns; change that with `--width`. It reads only oku's local cache, so it
is fast enough to run on every prompt and needs no network. It prints nothing
when no book is in progress, so the segment disappears. The cache is refreshed
whenever oku syncs, for example by `oku sync` or opening the dashboard.

```toml
# ~/.config/starship.toml
[custom.oku]
command = "oku line"
when = "command -v oku"
style = "bold red"
```

For tmux, add `set -g status-right '#(oku line) %H:%M'` to `~/.tmux.conf`.
`oku line --json` gives the full title, page, page count, percent and other book count.

### Use oku from an AI assistant (MCP)

`oku mcp` lets an AI assistant such as Claude answer questions about your
reading and add a book for you. It speaks the
[Model Context Protocol](https://modelcontextprotocol.io) (MCP), the standard
way assistants call outside tools. You don't run it yourself: the assistant
starts `oku mcp` on your machine when it needs it and stops it afterwards.
Nothing is hosted and no port is opened.

For Claude Code:

```sh
claude mcp add --scope user oku -- oku mcp
```

Any other client that can start a local MCP server takes the same command.
Most use a JSON entry like this one:

```json
{
  "mcpServers": {
    "oku": { "command": "oku", "args": ["mcp"] }
  }
}
```

Then ask in plain words, for example "how long did I read this week?" or
"add Piranesi to my want-to-read list".

| Tool | What it does | Needs a Hardcover login |
| --- | --- | --- |
| `reading_time` | Totals your reading timer over the last N weeks: minutes, sessions, per weekday and per book. | No |
| `list_sessions` | Lists your most recent reading timer sessions. | No |
| `list_library` | Lists the books on one shelf, with page progress and your rating, from the local cache. | No, but run `oku sync` first |
| `search_books` | Searches Hardcover's catalogue and says which results you already have. | Yes |
| `add_book` | Adds one book to your Want to Read shelf on Hardcover. | Yes |

Only `add_book` changes anything. It only ever adds to Want to Read: a book
that is already in your library, on any shelf, is left alone. The login is the
one from `oku auth login`; the tools that don't need it work without one.

**What the assistant can and can't see.** Your private notes, journal entries
and reviews are not offered by any tool, and your Hardcover token never appears
in anything a tool returns. Book titles, shelves, progress, ratings and timer
sessions are sent to the assistant you connected when it calls a tool.

**Hardcover's rule on AI training.** Hardcover's
[API terms](https://docs.hardcover.app/api/getting-started/) say: "By using the
API, you agree not to use to train large language models that are made publicly
available or used commercially." oku cannot enforce that for you, because it
has no say over what an assistant does with what it reads. Before connecting
one, turn off model training on your conversations in that assistant's
settings, or use one that doesn't train on them.

**Limits.** `oku mcp` runs on your own machine, so it works with desktop and
terminal clients that can start a local program, not with web-only or phone
apps. It cannot update reading progress, move a book between shelves, rate,
or start and stop the timer; use `oku` itself for those.

## Configuration

Run `oku config edit` to open your settings, or `oku config show` to see the
configuration and data paths. On macOS and Linux, the default configuration file
is `~/.config/oku/config.toml`; on Windows it is `%AppData%\oku\config.toml`.
`XDG_CONFIG_HOME` overrides the configuration directory. Existing Windows
installations may continue using the legacy `~/.config/oku/config.toml` file.

```toml
editor = "nvim"
use_fzf = false
default_list = "reading"
theme = "auto" # auto | dark | light | a named palette
```

### Themes

Press `T` in the dashboard to choose a theme. Type to filter the list, use
`↑`/`↓` (or `Ctrl+n`/`Ctrl+p`, `Tab`/`Shift+Tab`) to preview it live, then
press `Enter` to save it for future runs. `Esc` restores your previous theme.
While typing in a search or filter field, leave the field first with `Esc`.

The dashboard and colored CLI output adapt to light and dark terminals. Set
`theme` explicitly if your terminal reports its background incorrectly, or name
a palette to use it instead of the built-in one:

| `theme` | What you get |
| --- | --- |
| `auto` (default) | the built-in palette, for whichever background the terminal reports |
| `dark`, `light` | the built-in palette with a dark or light dashboard background |
| `oku`, `oku-light` | Oku's own palette: sumi ink (or washi paper) with a vermilion accent |
| `nord` | Nord |
| `tokyo-night` | Tokyo Night (night) |
| `dracula` | Dracula |
| `gruvbox-dark`, `gruvbox-light` | Gruvbox |
| `solarized-dark`, `solarized-light` | Solarized |
| `catppuccin-mocha` | Catppuccin Mocha |

Names are matched case-insensitively and an underscore reads as a hyphen, so
`Tokyo_Night` works too. Named palettes include their own dashboard background,
which changes along with the text and panels during live preview. `auto` keeps
your terminal's background. Themes color Oku's screen without changing your
terminal's color settings.

```sh
oku config theme                # list the values, marking the one in use
oku config theme --preview      # draw a swatch of every palette
oku config theme nord --preview # draw just that one
oku config theme nord           # write it to the config file
```

When a palette is named, the dashboard's help modal titles itself with it
(`Help · nord`), so a screenshot says which scheme it was taken in. A `theme`
value that is not one of these stops the coloured commands from starting, and
is reported by `oku config show`; `oku config` itself always runs, so the value
can be found and replaced.

`NO_COLOR` is supported; borders and a `▸` marker also indicate focus.

Oku caches library data in SQLite and refreshes it automatically. Run `oku sync`
for a full refresh, or use `oku reading --refresh` to refresh a reading list.

## Contributing

Use the Go version specified in [go.mod](go.mod), then run:

```sh
go test ./...
go vet ./...
go build ./cmd/oku
```

Open feature pull requests against `develop`. See the
[development and release guide](docs/development.md) for the branch workflow and
release steps. To try the development version:

```sh
go install github.com/Kameleon21/oku/cmd/oku@develop
```

[![Contributors](https://contrib.rocks/image?repo=Kameleon21/oku)](https://github.com/Kameleon21/oku/graphs/contributors)

## License

[MIT](LICENSE).

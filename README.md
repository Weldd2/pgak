# pgak

**English** · [Français](#pgak-français)

PostgreSQL TUI navigator for multi-environment workflows, 100% keyboard-driven with vim keybindings.

```
╭──────────────────────────────────────────────────────────╮
│ Connection: prod  │  Database: app  │  Schema: public    │  ← selection zone
╰──────────────────────────────────────────────────────────╯
╭─── Query (ctrl+e execute · ctrl+p history) ──────────────╮
│   1 SELECT * FROM users LIMIT 100                        │  ← vim editor
╰──────────────────────────────────────────────────────────╯
╭─── Results · 2 row(s) · 3ms ─────────────────────────────╮
│ id  │ email             │ created_at │                   │  ← results
╰──────────────────────────────────────────────────────────╯
 NORMAL                        tab zones · ctrl+t actions
```

The focused zone automatically expands.

## Installation

pgak is a single binary. You only need [Go](https://go.dev/dl/) 1.21 or newer (the exact toolchain is downloaded automatically).

### 1. Install Go

| OS | Command |
|---|---|
| macOS | `brew install go` ([Homebrew](https://brew.sh)) |
| Debian / Ubuntu | `sudo apt install golang-go` |
| Arch | `sudo pacman -S go` |
| Windows | `winget install GoLang.Go` |

Or grab an installer from [go.dev/dl](https://go.dev/dl/).

### 2. Install pgak

```sh
go install github.com/Weldd2/pgak@latest
```

The binary lands in `~/go/bin`. If `pgak` is not found afterwards, add that folder to your `PATH`:

```sh
# macOS (zsh) — use ~/.bashrc with bash
echo 'export PATH="$PATH:$(go env GOPATH)/bin"' >> ~/.zshrc && source ~/.zshrc
```

### 3. Run it

```sh
pgak
```

The navigator opens on the connections (`n` creates one): create your first connection from the form (host, port, user, database, password). The password is stored in the OS keychain — on macOS, the Keychain may ask you to allow access. Then type a query and press `ctrl+e`; `?` shows the help.

### Update / uninstall

```sh
go install github.com/Weldd2/pgak@latest   # update
rm "$(go env GOPATH)/bin/pgak"             # uninstall
```

### Build from source

```sh
git clone https://github.com/Weldd2/pgak.git
cd pgak
go build -o pgak .
./pgak
```

## Configuration

JSON file (`$XDG_CONFIG_HOME/pgak/config.json`, e.g., `~/Library/Application Support/pgak/config.json` on macOS) — also editable from the TUI (form):

```json
{
  "connections": [
    {
      "name": "local",
      "host": "localhost",
      "port": 5432,
      "user": "postgres",
      "database": "postgres",
      "sslmode": "prefer"
    },
    {
      "name": "staging",
      "host": "staging.example.com",
      "port": 5432,
      "user": "app",
      "database": "app",
      "sslmode": "require"
    }
  ]
}
```

Passwords are **never** written to this file: type them in the connection form (masked) and they are stored in the OS keychain (macOS Keychain, Secret Service on Linux, Credential Manager on Windows), under the service `pgak`.

For headless/CI use, an optional `"password_env": "PGAK_DB_PASSWORD"` field (JSON only) names an environment variable used when the keychain has no entry for the connection.

### Environment safeguards

Three optional fields per connection (also in the form) keep production apart from the rest:

```json
{ "name": "prod", "host": "…", "user": "app", "color": "red", "read_only": true, "confirm": true }
```

| Field | Effect |
|---|---|
| `color` | tints the header border and the connection name while it is open: `red`, `orange`, `yellow`, `green`, `blue`, `purple` |
| `read_only` | every transaction starts read-only (`default_transaction_read_only`): the server refuses writes. A guard against slips, not a security boundary — use a read-only role for that |
| `confirm` | asks (`y`) before running `DROP`, `TRUNCATE`, `ALTER … DROP`, or an `UPDATE` / `DELETE` without `WHERE` (keyword heuristic) |

### Global options

| Field | Effect |
|---|---|
| `max_rows` | rows loaded per statement (default `10000`, `-1` = no limit). Beyond it the result is truncated — the title says so — and the statement is stopped on the server |
| `export_dir` | where `ec` / `ej` write their files (default: the working directory; `~/` allowed) |

## Keybinds

### Window mode (zone selection)

At launch, pgak is in **window mode**: navigate between the three windows with vim keybinds, then "enter" a window.

| Key | Action |
|---|---|
| `h j k l` | move between windows |
| `g` / `G` | first / last window |
| `1` `2` `3` | jump to window n |
| `↵` / `i` | focus the selected window (query, results) |
| `space` | navigator (see [Navigator](#navigator-space)) |
| `q` | quit |

Once in a window, `esc` (in normal mode) returns to window mode. In the editor, `esc` unwinds vim modes: insert → normal → window mode.

The selected window has a yellow border; the focused window takes its zone color (red / green) and expands; the header turns blue as soon as it is selected.

The header (connection / database / schema) has no focus step: as soon as it is selected, `h` / `l` pick an item, `↵` (or `i`) opens the navigator on that level and `j` goes back down to the query; `space` opens the navigator there too.

### Global

| Key | Action |
|---|---|
| `tab` / `shift+tab` | next / previous window (outside insert mode) |
| `ctrl+j` / `ctrl+k` | next / previous window (everywhere) |
| `ctrl+e` / `F5` | execute the whole editor (queries separated by `;`) — in visual mode, the selection |
| `ctrl+x` / `F6` | execute the statement under the cursor (or the selection) |
| `esc` / `ctrl+c` while a query runs | cancel it on the server (the session stays usable; a second `ctrl+c` quits) |
| `ctrl+p` | query history (query zone) |
| `ctrl+t` | quick actions menu |
| `ctrl+q` | saved queries sidebar (also `@` in window mode) — see [Saved queries](#saved-queries-ctrlq) |
| `space` | navigator, in window mode, in the header, in the editor in normal mode and in the results (see below) |
| `ctrl+c` | quit |

While a statement runs the other keys wait: the connection runs one statement at a time. There is no timeout, a long query is stopped with `esc`.

The status bar shows `TX` while a transaction is open (`BEGIN` stays open between runs) and `TX FAILED` once it is aborted — only `ROLLBACK` goes through then. A lost connection (server restart, VPN) is reopened by the next run.

### Selection zone (blue)

`h`/`l` to choose connection / database / schema, `↵` opens the [navigator](#navigator-space) on that level, on the current entry.

### Query editor (red) — vim

Modes: normal / insert / replace (`R`) / visual (`v`) / visual-line (`V`). Every motion below works on its own, after an operator (`d3w`, `c)`, `y%`, `>}`…) and in visual mode. Counts combine (`2d3w` deletes 6 words).

| Motions | Keys |
|---|---|
| chars / lines | `h j k l`, arrows, `space` / `backspace` (`space` alone in normal mode opens the [navigator](#navigator-space); after a count, an operator or in visual mode it is the motion: `3<space>`, `d<space>`), `+` / `enter` / `-` / `_` (first non-blank of next / previous / nth line) |
| line | `0 ^ $ g_ \|` (`3\|` column 3, `2$` end of next line), `gm` middle |
| words / WORDs | `w b e ge` · `W B E gE` |
| find on line | `f F t T` + char, `;` / `,` repeat |
| buffer | `gg G` (with count: line n), `N%` (percent), `H M L` (screen top / middle / bottom) |
| scroll | `ctrl+d` / `ctrl+u` (half page), `ctrl+f` / `ctrl+b` (page), `zt zz zb` |
| paragraphs / sentences | `{ }` · `( )` |
| brackets | `%` (match), `[(` `[{` `])` `]}` (enclosing unmatched bracket) |
| search | `/` `?` + text + `↵` (smartcase), `n` / `N`, `*` / `#` (word under cursor), `g*` / `g#` |
| marks | `m{a-z}` set, `'{a-z}` (line) / `` `{a-z} `` (exact), `''` / ` `` ` back to the position before the last jump |

| Operators | Keys |
|---|---|
| delete / yank / change | `d` `y` `c` + motion or text object; doubled on lines: `dd yy cc` |
| indent | `>` `<` (`>>`, `3>>`, `>}`) |
| case | `g~` toggle, `gu` lower, `gU` upper (`g~~ guu gUU` on the line), `~` on the char |
| shortcuts | `x X s S D C Y`, `r` + char (`3rx`), `J` / `gJ` join (with count), `p P gp gP` paste (`gp`: cursor after) |
| repeat | `.` repeats the last change (`3.` with a new count), `u` undo, `ctrl+r` redo |

Text objects (after `d y c g~ gu gU` or in visual mode, `i` inner / `a` around): `w W` word / WORD, `s` sentence, `p` paragraph, `" ' `` ` `` quotes, `( ) b`, `{ } B`, `[ ]`, `< >` brackets (multi-line, nesting-aware).

Special cases follow vim: `cw` acts like `ce`, `dw` on the last word of a line keeps the line break, exclusive motions ending in column 1 become linewise (`d}`), `cc`/`S`/`o`/`O` keep the indent.

Insert mode: `ctrl+w` delete the word before the cursor, `ctrl+u` delete to the start of the line, `ctrl+n` completion, `tab` 4 spaces. Entering insert: `i a I A gI o O gi` (`gi`: where insert mode was last left).

Visual mode: motions and text objects extend the selection, `o` swaps the ends, `gv` reselects. Then `y d x c s` · `Y D X C S R` (linewise) · `> <` (with count) · `~ u U` · `J gJ` · `r` + char · `p` (replace with the register, the replaced text goes to the register).

- `esc`: insert → normal → window mode (in a modal: normal → close)
- Yanks also go to the system clipboard, and `p` / `P` paste it (also in visual mode, where `p` replaces the selection and `P` does so without overwriting the clipboard)
- Registers: `"a`–`"z` before a yank, delete or put (`"ayy`, `"ap`), `"A`–`"Z` append, `"0` is the last yank, `"_` the black hole, `"+` / `"*` / `""` the clipboard. As in vim with `clipboard=unnamed`, a named register keeps its text for itself (the clipboard is not touched).
- Completion follows the context of the statement under the cursor:
  - after `FROM`, `JOIN`, `UPDATE`, `INTO`: only tables, pinned first, then the most used, then alphabetically; the popup opens as soon as the space is typed;
  - where a column is expected (`SELECT`, `WHERE`, …): the columns of the tables of the statement first, then their aliases, then everything else (other columns, tables, keywords);
  - right after `JOIN … ON`: the join condition derived from the foreign keys, with the aliases (`FROM users u JOIN orders o ON ` → `o.user_id = u.id`), then the columns;
  - after `table.` or `alias.` (the alias is read from the query: `FROM users u` → `u.`): only the columns of that table.
  - When the popup opened before anything was typed, nothing is selected: `enter` breaks the line; `tab` takes the first item, `ctrl+n` / `ctrl+p` (or the arrows) choose. Once a character is typed, the first item is selected and `enter` accepts it. Names that need it are inserted quoted (`"Order Items"`).
- Not implemented: block visual (`ctrl+v`), numbered registers `"1`–`"9` shifting, macros, `=`, `:` commands. `ctrl+e`, `ctrl+x`, `ctrl+o`, `ctrl+p`, `ctrl+t`, `ctrl+j`, `ctrl+k`, and `space` in normal mode with nothing pending, are application shortcuts.

### Results (green)

- Navigation: `h j k l`, `0 $`, `gg G`, `ctrl+d` / `ctrl+u`, `K` / `M` / `J` (top / middle / bottom of screen)
- Tabs: `H` / `L` previous / next result tab (see below)
- Search: `/` + text (incremental, case-insensitive), `↵` to confirm, `n` / `N` next / previous match. Column names are searched too: a matching column comes first (`/email` jumps to the `email` column)
- Sort: `s` / `S` by the current column, ascending / descending (numbers as numbers, NULLs last)
- Record view: `v` shows the current row vertically with every value in full (JSON expanded) — `j` / `k` scroll, `h` / `l` previous / next row, `esc` closes
- Export: `ec` / `ej` write the loaded rows to `pgak-<date>.csv` / `.json` (see `export_dir`); JSON keeps numbers, booleans and json values typed
- Copy (system clipboard):

| Keys | Copy |
|---|---|
| `yc` | cell |
| `yC` | cell with column name |
| `yy` | row (TSV) |
| `yY` | row with headers |
| `yo` | entire column |
| `yO` | column with header |
| `ya` | all results (TSV) |
| `yi` / `yI` | current row / all rows as a SQL `INSERT` (table of the current column) |

- Edit a cell (runs an `UPDATE` on the source table):

| Keys | Action |
|---|---|
| `i` / `↵` | edit the current cell (cursor at the end) |
| `c` | change the cell (start from an empty value) |
| `↵` / `esc` | apply / cancel · `ctrl+u` `ctrl+w` `ctrl+k` delete · `←` `→` `home` `end` |

  The cell must come from a table column (not an expression or a view) and the table's primary key column(s) must be in the result: `SELECT id, name FROM users` is editable, `SELECT name FROM users` or `SELECT upper(name) …` is not. The statement is `UPDATE table SET col = $1 WHERE pk = $2 RETURNING col`: the value is sent as text and cast by the server (a bad value is reported, nothing is changed); the displayed cell is refreshed with the stored value. Typing `NULL` (any case) stores SQL NULL. Values are displayed in the server's text form, like psql (`{1,2}` for arrays, json as is, `2024-01-02 03:04:05+01` for timestamps), so a displayed value is always a valid input.

- Add or duplicate a row (runs an `INSERT` into the table of the current column):

| Keys | Action |
|---|---|
| `o` | new draft row under the current one |
| `p` | duplicate the current row as a draft (primary key left to its default) |
| `i` / `c` · `x` | fill a draft cell · reset it to the column default |
| `ctrl+s` / `esc` | insert the row / discard the draft |

  Nothing is written until `ctrl+s`: the draft only lives in the grid. Cells left on `default` are omitted from the `INSERT`, so sequences and defaults apply; the inserted row is refreshed with the stored values (`RETURNING`). If the server refuses the row (NOT NULL, unique…), the draft stays so you can fix it. Generated columns and columns from other tables (joins) cannot be filled.

- Delete a row: `dd` asks for a confirmation (`y`) then runs `DELETE … WHERE pk = …` on the table of the current column (same requirements as cell editing). On a draft row, `dd` just discards it.

- Follow foreign keys (the foreign keys come from the schema cache of the current schema):

| Keys | Action |
|---|---|
| `gd` | go to definition: the row the cell's foreign key references — `SELECT * FROM users WHERE id = '<value>'` |
| `gr` | go to references: the rows that reference the current row — `SELECT * FROM orders WHERE user_id = '<value>' LIMIT 100` |

  The cell must come from a table column (aliases are fine, expressions are not). `gd` needs a foreign key on that column; for a composite key every column of the key must be in the result. `gr` looks at the foreign keys referencing the table of the cell: when the cursor sits on a referenced column (e.g. `id`), only the keys referencing that column, otherwise all of them; the referenced columns must be in the result. When several foreign keys qualify, a list lets you pick one (`orders.user_id`, `invoices.(org, code)`). A NULL value has nothing to follow. The result opens in a new tab after the existing ones (`H` goes back); the editor and the history are not touched, and the next `ctrl+e` replaces all the tabs as usual.

- `q`: quit

#### Multiple queries → tabs

Several statements can be typed in the editor, separated by `;`. They run in order and each result opens in its own tab in the results zone, like browser or neovim tabs:

```
╭─── Results · 2 row(s) · 3ms ─────────────────────────────╮
│ 1:SELECT * FROM users…  2:SELECT count(*) …  3:UPDATE … │  ← tab bar (H / L)
│ id  │ email             │ created_at │                   │
```

- `H` / `L`: previous / next tab (wraps around)
- A failing statement gets a red tab showing the error; the other statements still run. The first failing tab is selected after the run.
- Semicolons inside strings, comments and `$$` bodies are not separators.
- The whole editor text is saved as one history entry.

### Modals (selects, form)

Selects open in normal mode, on the list:

| Key | Action |
|---|---|
| `j` / `k` | move down / up (`g` / `G` first / last, `ctrl+d` / `ctrl+u` half page) |
| `h` / `l` | scroll long lines sideways (`0` / `$` start / end) |
| `↵` | pick the highlighted item |
| `k` on the first item | go to the search bar, then `↵` to start typing (`/` or `i` from anywhere) |
| `esc` | close |

While searching (fuzzy), `↵` picks the top match, `↑` / `↓` move, `esc` goes back to the filtered list.

The connection form (`n` new, `e` edit on the connections of the navigator) **tests the connection** on `ctrl+s`: it is saved only if it opens. Otherwise the error is shown and the form stays open to fix it. A saved connection that fails to open brings the navigator back, on that connection.

## Quick actions (`ctrl+t`)

- Search for a table (`SELECT * … LIMIT 100`), table columns (types, nullability, defaults), count table rows, table indexes: open the navigator on the tables (see [Navigator](#navigator-space)), `l` / `↵` running that action
- List schema tables
- Table sizes
- Active connections / slow queries
- Explain the query: `EXPLAIN` of the statement under the cursor (not executed)
- Explain analyze: `EXPLAIN (ANALYZE, BUFFERS)` — it runs the statement, so it is refused for one that writes
- Edit connections: the navigator on the connections

## Navigator (`space`)

`space` opens the navigator: connections, databases, schemas and tables browsed like the directories of a file manager (as in yazi or ranger) — connection → database → schema → table. It opens on the tables of the current schema, on the best ranked one (on the connections while nothing is connected). `space` opens it in window mode, in the header, in the editor in normal mode with nothing pending and in the results grid; wherever `space` is text or part of a command (insert mode, `d<space>`, `f<space>`, `r<space>`, a count, a register, visual mode, a search prompt, another modal), it keeps its meaning. History, explain and the other actions stay on `ctrl+p` and `ctrl+t`.

Three panes side by side: the parent level on the left (the entry you are in highlighted), the current level in the middle, and on the right the preview of the highlighted entry — its children, from what is already known (no query while moving):

- a table: its columns with type, `PK`, `NOT NULL` and `→ table.column` for foreign keys, then the foreign keys that reference it ("Referenced by");
- a schema: its tables (another schema of the database is loaded in the background the first time, "loading…" meanwhile);
- a database: its schemas when it is the open one (another one is not dialed just for a preview);
- a connection: its settings (server, user, database, sslmode, read-only, confirm, color) and, for the open one, its databases.

The title shows the path (`connection / database / schema`). On a narrow terminal the parent pane goes first, then the preview.

| Key | Action |
|---|---|
| `j` / `k` (arrows) | move (`g` / `G` first / last, `ctrl+d` / `ctrl+u` half page) |
| `h` (`←`) | up one level, back on the entry you came from |
| `l` (`→`, `↵`) | open the entry: connect to a connection, switch to a database, make a schema the current one (search_path), then list its children — no reconnection when it is already the current one; on a table, run `SELECT * … LIMIT 100` (or the action chosen in `ctrl+t`) and close |
| `/` | filter the level (fuzzy): `↵` keeps the filter, `esc` clears it; changing level clears it too |
| `esc` / `q` | close |

On the schemas, `m` pins / unpins the highlighted schema: pinned schemas come first (`★`), `●` marks the current one. While the current schema is still the default `public` (and it is not pinned), arriving on the schemas puts the cursor on the first pinned one. Like table pins they live in `usage.json`, per database, shared across connections.

Connecting or switching database runs in the background: the navigator stays open (`connecting…` on the entry) and `esc` cancels. On success it descends into the new connection / database; on failure it stays on the entry, the error in the status bar.

On the tables — pinned ones first (`★`), then the most used (see `usage.json` below), then alphabetically:

| Key | Action on the highlighted table |
|---|---|
| `c` | columns |
| `n` | count rows |
| `x` | indexes |
| `y` | copy the qualified name (`"schema"."table"`) to the clipboard |
| `m` | pin / unpin (the navigator stays open, on the same table) |

Running an action counts as a use of the table. Pins are stored in `usage.json`, per database and schema, shared across connections.

On the connections — last opened first: `e` edit, `n` new, `x` delete. The form opens over the navigator, which is back once it closes.

## Saved queries (`ctrl+q`)

A favorite query is saved once, with parameters, and called from the editor by its name:

```sql
@user-flags(42, 23, 31)
```

On `ctrl+e` / `ctrl+x` the call is replaced by the SQL of the query, its `:name` placeholders replaced by the arguments. The history keeps the script as typed.

**Writing a call.** In insert mode, `@` opens the completion on the saved queries of the current connection, shown with their signature (`@user-flags(user_id, center_id, feature=NULL)`); the typed text filters them (names starting with it first, then names containing it). Accepting writes `@name()` with the cursor between the parentheses, and a hint above the cursor shows the signature, the parameter being typed highlighted.

- Arguments are positional, named (`@user-flags(center_id => 23, user_id => 42)`), or both — positional ones first.
- A parameter declared with a default (`limit=100`) may be left out.
- Arguments are **pasted as SQL text**, not bound: `42`, `'alice'`, `now() - interval '1 day'`, `(1, 2, 3)`. `:name` is replaced inside strings and dollar-quoted bodies too, so a `DO $$ … $$` block can take parameters: write `':schema'` in the SQL and call with a bare `@q(public)`, or `:schema` and call with `@q('public')`. Comments, casts (`x::int`) and a colon glued to a word (`'12:30'`, `a[1:n]`) are left alone.
- A call can stand anywhere its SQL can: alone, or inside a statement — `SELECT count(*) FROM (@user-flags(42, 23)) f`. A saved query may call another one.
- A name that is not a saved query of the connection is sent as written (`@` is also a PostgreSQL operator).

**The sidebar.** `ctrl+q` opens a panel on the right listing the saved queries, with a preview (signature, description, connections, SQL) of the one highlighted. Queries that are not available on the current connection are dimmed, last.

| Key | Action |
|---|---|
| `j` / `k`, `g` / `G` | move |
| `↵` / `i` / `l` | write the call in the editor, cursor between the parentheses (insert mode) |
| `e` | edit the query (form) |
| `n` | new query, from the statement under the cursor of the editor (or the selection) |
| `x` | delete (asks `y`) |
| `y` | copy the SQL to the clipboard |
| `/` | filter (name and description) |
| `esc` / `h` | back to the windows — the panel stays open, as a reminder |
| `q` / `ctrl+q` | close |

In the form, `j` / `k` move between the fields and `i` edits; on the SQL, `i` / `↵` enters an embedded vim editor (same completion as the main one; `esc` in normal mode comes back to the fields). `ctrl+s` saves.

**In the config file.** The same queries live in `config.json` (`ctrl+o`), under `queries`:

```json
{
  "queries": [
    {
      "name": "user-flags",
      "description": "feature flags enabled for a user, per center",
      "params": ["user_id", "center_id", "feature=NULL"],
      "connections": ["prod", "staging"],
      "sql": [
        "SELECT u.email, c.name AS center, f.key",
        "FROM user_feature_flags f",
        "JOIN users u ON u.id = f.user_id",
        "JOIN centers c ON c.id = f.center_id",
        "WHERE f.user_id = :user_id AND f.center_id IN (:center_id)",
        "  AND (:feature IS NULL OR f.key = :feature)"
      ]
    }
  ]
}
```

| Field | Effect |
|---|---|
| `name` | what follows `@`: letters, digits, `_` and `-` |
| `description` | shown in the sidebar |
| `params` | parameters in call order; `name=default` makes one optional. Left out: the `:name` of the SQL, in order of first appearance |
| `connections` | connections the query belongs to; left out: all of them. A query bound to a connection may share its name with a global one, which it overrides there |
| `sql` | a string, or an array of lines |

## History

Executed queries are stored in history (`history.json`, max 500 entries, deduplicated) and reloadable with `ctrl+p` + fuzzy search.

The tables named by successful statements are counted in `usage.json` (next to the config), per database and schema and shared across connections, with a score that halves every 14 days. On the first launch it is seeded from the history.

## Logs & troubleshooting

Connections and query errors are logged in `pgak.log` next to the config (e.g., `~/Library/Application Support/pgak/pgak.log` on macOS):

```sh
tail -f ~/Library/Application\ Support/pgak/pgak.log
```

Common pitfalls:
- **Docker container**: check the *mapped* port (`docker ps`), e.g., `0.0.0.0:5434->5432/tcp` → connect on port **5434**, not 5432.
- **Password**: edit the connection (`e`) and type it in the form — it goes to the OS keychain. On Linux this needs a running Secret Service (gnome-keyring, KWallet…); otherwise use `password_env`.

## Tests

```sh
go test ./...                 # unit tests
PGAK_LIVE=1 go test ./...     # + integration tests (local postgres required)
```

CI (`.github/workflows/ci.yml`) runs gofmt, `go vet` and the unit tests on every push. Pushing a `v*` tag builds the release binaries with GoReleaser (`.goreleaser.yaml`); `pgak --version` prints the version.

---

## License

[MIT](LICENSE) — use, modify, fork and redistribute freely, for any purpose.

# pgak (Français)

[English](#pgak) · **Français**

TUI de navigation PostgreSQL multi-environnements, 100 % pilotable au clavier avec des keybinds vim.

```
╭──────────────────────────────────────────────────────────╮
│ Connexion: prod  │  Base: app  │  Schéma: public         │  ← zone sélection
╰──────────────────────────────────────────────────────────╯
╭─── Requête (ctrl+e exécuter · ctrl+p historique) ────────╮
│   1 SELECT * FROM users LIMIT 100                        │  ← éditeur vim
╰──────────────────────────────────────────────────────────╯
╭─── Résultats · 2 ligne(s) · 3ms ─────────────────────────╮
│ id  │ email             │ created_at │                   │  ← résultats
╰──────────────────────────────────────────────────────────╯
 NORMAL                        tab zones · ctrl+t actions
```

La zone qui a le focus s'agrandit automatiquement.

## Installation

pgak tient en un seul binaire. Il suffit d'avoir [Go](https://go.dev/dl/) 1.21 ou plus récent (la bonne toolchain est téléchargée automatiquement).

### 1. Installer Go

| OS | Commande |
|---|---|
| macOS | `brew install go` ([Homebrew](https://brew.sh)) |
| Debian / Ubuntu | `sudo apt install golang-go` |
| Arch | `sudo pacman -S go` |
| Windows | `winget install GoLang.Go` |

Ou via un installeur depuis [go.dev/dl](https://go.dev/dl/).

### 2. Installer pgak

```sh
go install github.com/Weldd2/pgak@latest
```

Le binaire est placé dans `~/go/bin`. Si `pgak` est introuvable ensuite, ajoutez ce dossier au `PATH` :

```sh
# macOS (zsh) — utiliser ~/.bashrc avec bash
echo 'export PATH="$PATH:$(go env GOPATH)/bin"' >> ~/.zshrc && source ~/.zshrc
```

### 3. Lancer

```sh
pgak
```

Le navigateur s'ouvre sur les connexions (`n` en crée une) : créez votre première connexion depuis le formulaire (hôte, port, utilisateur, base, mot de passe). Le mot de passe est stocké dans le trousseau du système — sur macOS, le Trousseau peut demander d'autoriser l'accès. Tapez ensuite une requête et faites `ctrl+e` ; `?` affiche l'aide.

### Mise à jour / désinstallation

```sh
go install github.com/Weldd2/pgak@latest   # mise à jour
rm "$(go env GOPATH)/bin/pgak"             # désinstallation
```

### Compiler depuis les sources

```sh
git clone https://github.com/Weldd2/pgak.git
cd pgak
go build -o pgak .
./pgak
```

## Configuration

Fichier JSON (`$XDG_CONFIG_HOME/pgak/config.json`, soit `~/Library/Application Support/pgak/config.json` sur macOS) — éditable aussi depuis le TUI (formulaire) :

```json
{
  "connections": [
    {
      "name": "local",
      "host": "localhost",
      "port": 5432,
      "user": "postgres",
      "database": "postgres",
      "sslmode": "prefer"
    },
    {
      "name": "staging",
      "host": "staging.example.com",
      "port": 5432,
      "user": "app",
      "database": "app",
      "sslmode": "require"
    }
  ]
}
```

Les mots de passe ne sont **jamais** écrits dans ce fichier : saisissez-les dans le formulaire de connexion (masqués), ils sont stockés dans le trousseau du système (Trousseau macOS, Secret Service sous Linux, Credential Manager sous Windows), sous le service `pgak`.

Pour un usage headless/CI, un champ optionnel `"password_env": "PGAK_DB_PASSWORD"` (JSON uniquement) désigne une variable d'environnement utilisée quand le trousseau n'a pas d'entrée pour la connexion.

### Garde-fous par environnement

Trois champs optionnels par connexion (aussi dans le formulaire) distinguent la production du reste :

```json
{ "name": "prod", "host": "…", "user": "app", "color": "red", "read_only": true, "confirm": true }
```

| Champ | Effet |
|---|---|
| `color` | teinte la bordure de l'en-tête et le nom de la connexion tant qu'elle est ouverte : `red`, `orange`, `yellow`, `green`, `blue`, `purple` |
| `read_only` | chaque transaction démarre en lecture seule (`default_transaction_read_only`) : le serveur refuse les écritures. Un garde-fou contre les maladresses, pas une barrière de sécurité — pour cela, utilisez un rôle en lecture seule |
| `confirm` | demande (`y`) avant d'exécuter `DROP`, `TRUNCATE`, `ALTER … DROP`, ou un `UPDATE` / `DELETE` sans `WHERE` (heuristique par mots-clés) |

### Options globales

| Champ | Effet |
|---|---|
| `max_rows` | lignes chargées par requête (défaut `10000`, `-1` = sans limite). Au-delà le résultat est tronqué — le titre l'indique — et la requête est arrêtée côté serveur |
| `export_dir` | dossier où `ec` / `ej` écrivent leurs fichiers (défaut : le dossier courant ; `~/` accepté) |

## Keybinds

### Mode fenêtre (sélection de zone)

Au lancement, pgak est en **mode fenêtre** : on se déplace entre les trois fenêtres avec les keybinds vim, puis on « entre » dans une fenêtre.

| Touche | Action |
|---|---|
| `h j k l` | se déplacer entre les fenêtres |
| `g` / `G` | première / dernière fenêtre |
| `1` `2` `3` | aller à la fenêtre n |
| `↵` / `i` | donner le focus à la fenêtre sélectionnée (requête, résultats) |
| `espace` | navigateur (voir [Navigateur](#navigateur-espace)) |
| `q` | quitter |

Une fois dans une fenêtre, `esc` (en mode normal) revient au mode fenêtre. Dans l'éditeur, `esc` dépile d'abord les modes vim : insertion → normal → mode fenêtre.

La fenêtre sélectionnée a une bordure jaune ; la fenêtre focus prend la couleur de sa zone (rouge / vert) et s'agrandit ; l'en-tête passe en bleu dès qu'il est sélectionné.

L'en-tête (connexion / base / schéma) n'a pas d'étape de focus : dès qu'il est sélectionné, `h` / `l` choisissent un élément, `↵` (ou `i`) ouvre le navigateur sur ce niveau et `j` redescend à la requête ; `espace` y ouvre aussi le navigateur.

### Global

| Touche | Action |
|---|---|
| `tab` / `shift+tab` | fenêtre suivante / précédente (hors mode insertion) |
| `ctrl+j` / `ctrl+k` | fenêtre suivante / précédente (partout) |
| `ctrl+e` / `F5` | exécuter tout l'éditeur (requêtes séparées par `;`) — en mode visuel, la sélection |
| `ctrl+x` / `F6` | exécuter la requête sous le curseur (ou la sélection) |
| `esc` / `ctrl+c` pendant une requête | l'annuler côté serveur (la session reste utilisable ; un second `ctrl+c` quitte) |
| `ctrl+p` | historique des requêtes (zone requête) |
| `ctrl+t` | menu quick actions |
| `ctrl+q` | panneau des requêtes enregistrées (aussi `@` en mode fenêtre) — voir [Requêtes enregistrées](#requêtes-enregistrées-ctrlq) |
| `espace` | navigateur, en mode fenêtre, dans l'en-tête, dans l'éditeur en mode normal et dans les résultats (voir plus bas) |
| `ctrl+c` | quitter |

Pendant qu'une requête tourne, les autres touches attendent : la connexion n'exécute qu'une requête à la fois. Il n'y a pas de timeout, une requête longue s'arrête avec `esc`.

La barre de statut affiche `TX` tant qu'une transaction est ouverte (`BEGIN` reste ouvert entre deux exécutions) et `TX ÉCHEC` une fois qu'elle a échoué — seul `ROLLBACK` passe alors. Une connexion perdue (redémarrage du serveur, VPN) est rouverte à l'exécution suivante.

### Zone sélection (bleue)

`h`/`l` pour choisir connexion / base / schéma, `↵` ouvre le [navigateur](#navigateur-espace) sur ce niveau, sur l'entrée courante.

### Éditeur de requête (rouge) — vim

Modes : normal / insertion / remplacement (`R`) / visuel (`v`) / visuel-ligne (`V`). Chaque motion ci-dessous fonctionne seule, après un opérateur (`d3w`, `c)`, `y%`, `>}`…) et en mode visuel. Les compteurs se combinent (`2d3w` supprime 6 mots).

| Motions | Touches |
|---|---|
| caractères / lignes | `h j k l`, flèches, `espace` / `backspace` (`espace` seul en mode normal ouvre le [navigateur](#navigateur-espace) ; après un compteur, un opérateur ou en mode visuel c'est la motion : `3<espace>`, `d<espace>`), `+` / `↵` / `-` / `_` (premier non-blanc de la ligne suivante / précédente / n-ième) |
| ligne | `0 ^ $ g_ \|` (`3\|` colonne 3, `2$` fin de la ligne suivante), `gm` milieu |
| mots / MOTS | `w b e ge` · `W B E gE` |
| recherche sur la ligne | `f F t T` + caractère, `;` / `,` répéter |
| buffer | `gg G` (avec compteur : ligne n), `N%` (pourcentage), `H M L` (haut / milieu / bas de l'écran) |
| défilement | `ctrl+d` / `ctrl+u` (demi-page), `ctrl+f` / `ctrl+b` (page), `zt zz zb` |
| paragraphes / phrases | `{ }` · `( )` |
| parenthèses | `%` (correspondante), `[(` `[{` `])` `]}` (parenthèse englobante non fermée) |
| recherche | `/` `?` + texte + `↵` (smartcase), `n` / `N`, `*` / `#` (mot sous le curseur), `g*` / `g#` |
| marques | `m{a-z}` poser, `'{a-z}` (ligne) / `` `{a-z} `` (exact), `''` / ` `` ` revenir avant le dernier saut |

| Opérateurs | Touches |
|---|---|
| supprimer / copier / changer | `d` `y` `c` + motion ou objet de texte ; doublé sur les lignes : `dd yy cc` |
| indentation | `>` `<` (`>>`, `3>>`, `>}`) |
| casse | `g~` inverser, `gu` minuscules, `gU` majuscules (`g~~ guu gUU` sur la ligne), `~` sur le caractère |
| raccourcis | `x X s S D C Y`, `r` + caractère (`3rx`), `J` / `gJ` joindre (avec compteur), `p P gp gP` coller (`gp` : curseur après) |
| répétition | `.` rejoue le dernier changement (`3.` avec un nouveau compteur), `u` undo, `ctrl+r` redo |

Objets de texte (après `d y c g~ gu gU` ou en visuel, `i` intérieur / `a` autour) : `w W` mot / MOT, `s` phrase, `p` paragraphe, `" ' `` ` `` guillemets, `( ) b`, `{ } B`, `[ ]`, `< >` parenthèses (multi-lignes, imbrication gérée).

Les cas particuliers suivent vim : `cw` agit comme `ce`, `dw` sur le dernier mot d'une ligne garde le retour à la ligne, une motion exclusive qui finit en colonne 1 devient linéaire (`d}`), `cc`/`S`/`o`/`O` conservent l'indentation.

Mode insertion : `ctrl+w` supprime le mot avant le curseur, `ctrl+u` supprime jusqu'au début de la ligne, `ctrl+n` complétion, `tab` 4 espaces. Entrer en insertion : `i a I A gI o O gi` (`gi` : là où l'insertion a été quittée).

Mode visuel : motions et objets de texte étendent la sélection, `o` échange les extrémités, `gv` resélectionne. Puis `y d x c s` · `Y D X C S R` (lignes entières) · `> <` (avec compteur) · `~ u U` · `J gJ` · `r` + caractère · `p` (remplace par le registre, le texte remplacé va dans le registre).

- `esc` : insertion → normal → mode fenêtre (dans une modale : normal → fermeture)
- Les yanks vont aussi dans le presse-papier système, et `p` / `P` le collent (aussi en mode visuel, où `p` remplace la sélection et `P` fait de même sans écraser le presse-papier)
- Registres : `"a`–`"z` avant un yank, une suppression ou un collage (`"ayy`, `"ap`), `"A`–`"Z` ajoutent à la suite, `"0` est le dernier yank, `"_` le trou noir, `"+` / `"*` / `""` le presse-papier. Comme vim avec `clipboard=unnamed`, un registre nommé garde son texte pour lui (le presse-papier n'est pas touché).
- La complétion suit le contexte de la requête sous le curseur :
  - après `FROM`, `JOIN`, `UPDATE`, `INTO` : seulement les tables, épinglées d'abord, puis les plus utilisées, puis par ordre alphabétique ; le popup s'ouvre dès l'espace tapé ;
  - là où une colonne est attendue (`SELECT`, `WHERE`, …) : les colonnes des tables de la requête d'abord, puis leurs alias, puis tout le reste (autres colonnes, tables, mots-clés) ;
  - juste après `JOIN … ON` : la condition de jointure déduite des clés étrangères, avec les alias (`FROM users u JOIN orders o ON ` → `o.user_id = u.id`), puis les colonnes ;
  - après `table.` ou `alias.` (l'alias est lu dans la requête : `FROM users u` → `u.`) : seulement les colonnes de cette table.
  - Quand le popup s'est ouvert sans rien de tapé, rien n'est sélectionné : `enter` fait un saut de ligne ; `tab` prend le premier élément, `ctrl+n` / `ctrl+p` (ou les flèches) choisissent. Dès qu'un caractère est tapé, le premier élément est sélectionné et `enter` l'accepte. Les noms qui l'exigent sont insérés entre guillemets (`"Order Items"`).
- Non implémenté : visuel par blocs (`ctrl+v`), décalage des registres numérotés `"1`–`"9`, macros, `=`, commandes `:`. `ctrl+e`, `ctrl+x`, `ctrl+o`, `ctrl+p`, `ctrl+t`, `ctrl+j`, `ctrl+k`, ainsi que `espace` en mode normal sans commande en cours, sont des raccourcis de l'application.

### Résultats (verte)

- Navigation : `h j k l`, `0 $`, `gg G`, `ctrl+d` / `ctrl+u`, `K` / `M` / `J` (haut / milieu / bas de l'écran)
- Onglets : `H` / `L` onglet de résultat précédent / suivant (voir ci-dessous)
- Recherche : `/` + texte (incrémentale, insensible à la casse), `↵` pour valider, `n` / `N` occurrence suivante / précédente. Les noms de colonnes sont aussi cherchés : une colonne qui correspond passe en premier (`/email` saute à la colonne `email`)
- Tri : `s` / `S` sur la colonne courante, croissant / décroissant (nombres comparés comme des nombres, NULL en dernier)
- Vue fiche : `v` affiche la ligne courante à la verticale avec chaque valeur en entier (JSON déplié) — `j` / `k` défilent, `h` / `l` ligne précédente / suivante, `esc` ferme
- Export : `ec` / `ej` écrivent les lignes chargées dans `pgak-<date>.csv` / `.json` (voir `export_dir`) ; le JSON garde nombres, booléens et valeurs json typés
- Copie (presse-papier système) :

| Touches | Copie |
|---|---|
| `yc` | cellule |
| `yC` | cellule avec nom de colonne |
| `yy` | ligne (TSV) |
| `yY` | ligne avec en-têtes |
| `yo` | colonne entière |
| `yO` | colonne avec en-tête |
| `ya` | tout le résultat (TSV) |
| `yi` / `yI` | ligne courante / toutes les lignes en `INSERT` SQL (table de la colonne courante) |

- Éditer une cellule (exécute un `UPDATE` sur la table d'origine) :

| Touches | Action |
|---|---|
| `i` / `↵` | éditer la cellule courante (curseur à la fin) |
| `c` | changer la cellule (partir d'une valeur vide) |
| `↵` / `esc` | appliquer / annuler · `ctrl+u` `ctrl+w` `ctrl+k` effacer · `←` `→` `home` `end` |

  La cellule doit provenir d'une colonne de table (pas une expression ni une vue) et la ou les colonnes de la clé primaire doivent être dans le résultat : `SELECT id, name FROM users` est éditable, `SELECT name FROM users` ou `SELECT upper(name) …` ne l'est pas. La requête est `UPDATE table SET col = $1 WHERE pk = $2 RETURNING col` : la valeur est envoyée en texte et convertie par le serveur (une valeur invalide est signalée, rien n'est modifié) ; la cellule affichée est rafraîchie avec la valeur enregistrée. Saisir `NULL` (quelle que soit la casse) enregistre un NULL SQL. Les valeurs sont affichées dans la forme texte du serveur, comme psql (`{1,2}` pour les tableaux, le json tel quel, `2024-01-02 03:04:05+01` pour les timestamps) : une valeur affichée est donc toujours une saisie valide.

- Ajouter ou dupliquer une ligne (lance un `INSERT` dans la table de la colonne courante) :

| Touches | Action |
|---|---|
| `o` | nouvelle ligne en brouillon sous la ligne courante |
| `p` | dupliquer la ligne courante en brouillon (clé primaire laissée à sa valeur par défaut) |
| `i` / `c` · `x` | remplir une cellule du brouillon · la remettre à la valeur par défaut |
| `ctrl+s` / `esc` | insérer la ligne / abandonner le brouillon |

  Rien n'est écrit avant `ctrl+s` : le brouillon ne vit que dans la grille. Les cellules laissées sur `défaut` sont omises de l'`INSERT` (séquences et valeurs par défaut s'appliquent) ; la ligne insérée est rafraîchie avec les valeurs enregistrées (`RETURNING`). Si le serveur refuse la ligne (NOT NULL, unicité…), le brouillon reste pour être corrigé. Les colonnes générées et celles d'autres tables (jointures) ne peuvent pas être remplies.

- Supprimer une ligne : `dd` demande une confirmation (`y`) puis exécute `DELETE … WHERE pk = …` sur la table de la colonne courante (mêmes conditions que l'édition de cellule). Sur un brouillon, `dd` l'abandonne simplement.

- Suivre les clés étrangères (elles viennent du cache du schéma courant) :

| Touches | Action |
|---|---|
| `gd` | aller à la définition : la ligne référencée par la clé étrangère de la cellule — `SELECT * FROM users WHERE id = '<valeur>'` |
| `gr` | aller aux références : les lignes qui référencent la ligne courante — `SELECT * FROM orders WHERE user_id = '<valeur>' LIMIT 100` |

  La cellule doit venir d'une colonne de table (les alias passent, pas les expressions). `gd` demande une clé étrangère sur cette colonne ; pour une clé composite, toutes ses colonnes doivent être dans le résultat. `gr` regarde les clés étrangères qui référencent la table de la cellule : si le curseur est sur une colonne référencée (ex. `id`), seulement celles qui la référencent, sinon toutes ; les colonnes référencées doivent être dans le résultat. Si plusieurs clés conviennent, une liste permet d'en choisir une (`orders.user_id`, `invoices.(org, code)`). Une valeur NULL n'a rien à suivre. Le résultat s'ouvre dans un nouvel onglet après les autres (`H` pour revenir) ; l'éditeur et l'historique ne sont pas touchés, et le `ctrl+e` suivant remplace tous les onglets comme d'habitude.

- `q` : quitter

#### Plusieurs requêtes → onglets

On peut saisir plusieurs requêtes dans l'éditeur, séparées par `;`. Elles s'exécutent dans l'ordre et chaque résultat s'ouvre dans son propre onglet de la zone résultats, comme les tabs d'un navigateur ou de neovim :

```
╭─── Résultats · 2 ligne(s) · 3ms ─────────────────────────╮
│ 1:SELECT * FROM users…  2:SELECT count(*) …  3:UPDATE … │  ← barre d'onglets (H / L)
│ id  │ email             │ created_at │                   │
```

- `H` / `L` : onglet précédent / suivant (en boucle)
- Une requête en échec a un onglet rouge qui affiche l'erreur ; les autres s'exécutent quand même. Le premier onglet en erreur est sélectionné après l'exécution.
- Les `;` dans les chaînes, les commentaires et les corps `$$` ne sont pas des séparateurs.
- Tout le texte de l'éditeur est enregistré comme une seule entrée d'historique.

### Modales (selects, formulaire)

Les selects s'ouvrent en mode normal, sur la liste :

| Touche | Action |
|---|---|
| `j` / `k` | descendre / monter (`g` / `G` premier / dernier, `ctrl+d` / `ctrl+u` demi-page) |
| `h` / `l` | défiler horizontalement les lignes longues (`0` / `$` début / fin) |
| `↵` | choisir l'élément surligné |
| `k` sur le premier élément | aller sur la barre de recherche, puis `↵` pour taper (`/` ou `i` depuis n'importe où) |
| `esc` | fermer |

Pendant la recherche (floue), `↵` choisit le premier résultat, `↑` / `↓` déplacent, `esc` revient à la liste filtrée.

Le formulaire de connexion (`n` nouvelle, `e` éditer sur les connexions du navigateur) **teste la connexion** au `ctrl+s` : elle n'est enregistrée que si elle s'ouvre. Sinon l'erreur est affichée et le formulaire reste ouvert pour corriger. Une connexion enregistrée qui échoue à l'ouverture ramène au navigateur, sur cette connexion.

## Quick actions (`ctrl+t`)

- Rechercher une table (`SELECT * … LIMIT 100`), colonnes d'une table (types, nullabilité, défauts), compter les lignes d'une table, index d'une table : ouvrent le navigateur sur les tables (voir [Navigateur](#navigateur-espace)), `l` / `↵` lançant cette action
- Lister les tables du schéma
- Taille des tables
- Connexions actives / requêtes lentes
- Plan de la requête : `EXPLAIN` de la requête sous le curseur (non exécutée)
- Plan avec exécution : `EXPLAIN (ANALYZE, BUFFERS)` — la requête est exécutée, donc refusé pour une requête qui écrit
- Éditer les connexions : le navigateur sur les connexions

## Navigateur (`espace`)

`espace` ouvre le navigateur : connexions, bases, schémas et tables parcourus comme les dossiers d'un gestionnaire de fichiers (à la yazi ou ranger) — connexion → base → schéma → table. Il s'ouvre sur les tables du schéma courant, sur la mieux classée (sur les connexions tant que rien n'est connecté). `espace` l'ouvre en mode fenêtre, dans l'en-tête, dans l'éditeur en mode normal sans commande en cours et dans la grille de résultats ; là où `espace` est du texte ou fait partie d'une commande (insertion, `d<espace>`, `f<espace>`, `r<espace>`, un compteur, un registre, le mode visuel, une recherche, une autre modale), il garde son sens. L'historique, explain et les autres actions restent sur `ctrl+p` et `ctrl+t`.

Trois panneaux côte à côte : à gauche le niveau parent (l'entrée dans laquelle on se trouve en surbrillance), au milieu le niveau courant, à droite l'aperçu de l'entrée surlignée — ses enfants, à partir de ce qui est déjà connu (aucune requête pendant la navigation) :

- une table : ses colonnes avec type, `PK`, `NOT NULL` et `→ table.colonne` pour les clés étrangères, puis les clés étrangères qui pointent vers elle (« Référencée par ») ;
- un schéma : ses tables (un autre schéma de la base est chargé en arrière-plan la première fois, « chargement… » en attendant) ;
- une base : ses schémas quand c'est la base ouverte (on ne se connecte pas à une autre juste pour un aperçu) ;
- une connexion : ses réglages (serveur, utilisateur, base, sslmode, lecture seule, confirmation, couleur) et, pour celle qui est ouverte, ses bases.

Le titre affiche le chemin (`connexion / base / schéma`). Sur un terminal étroit, le panneau parent disparaît d'abord, puis l'aperçu.

| Touche | Action |
|---|---|
| `j` / `k` (flèches) | se déplacer (`g` / `G` premier / dernier, `ctrl+d` / `ctrl+u` demi-page) |
| `h` (`←`) | remonter d'un niveau, sur l'entrée d'où l'on vient |
| `l` (`→`, `↵`) | ouvrir l'entrée : se connecter à une connexion, passer sur une base, faire d'un schéma le schéma courant (search_path), puis lister ses enfants — sans reconnexion si c'est déjà l'entrée courante ; sur une table, lancer `SELECT * … LIMIT 100` (ou l'action choisie dans `ctrl+t`) et fermer |
| `/` | filtrer le niveau (recherche floue) : `↵` garde le filtre, `esc` l'efface ; changer de niveau l'efface aussi |
| `esc` / `q` | fermer |

Sur les schémas, `m` épingle / désépingle le schéma surligné : les schémas épinglés viennent en premier (`★`), `●` marque le schéma courant. Tant que le schéma courant est le `public` par défaut (et qu'il n'est pas épinglé), l'arrivée sur les schémas place le curseur sur le premier épinglé. Comme les épingles de tables, elles sont dans `usage.json`, par base, partagées entre connexions.

La connexion ou le changement de base se font en arrière-plan : le navigateur reste ouvert (`connexion…` sur l'entrée) et `esc` annule. En cas de succès il descend dans la nouvelle connexion / base ; en cas d'échec il reste sur l'entrée, l'erreur dans la barre d'état.

Sur les tables — les épinglées d'abord (`★`), puis les plus utilisées (voir `usage.json` plus bas), puis par ordre alphabétique :

| Touche | Action sur la table surlignée |
|---|---|
| `c` | colonnes |
| `n` | compter les lignes |
| `x` | index |
| `y` | copie le nom qualifié (`"schéma"."table"`) dans le presse-papier |
| `m` | épingle / désépingle (le navigateur reste ouvert, sur la même table) |

Lancer une action compte comme une utilisation de la table. Les épingles sont enregistrées dans `usage.json`, par base et schéma, partagées entre connexions.

Sur les connexions — de la plus récemment ouverte à la plus ancienne : `e` éditer, `n` nouvelle, `x` supprimer. Le formulaire s'ouvre par-dessus le navigateur, qui revient quand il se ferme.

## Requêtes enregistrées (`ctrl+q`)

Une requête favorite s'enregistre une fois, avec ses paramètres, et s'appelle depuis l'éditeur par son nom :

```sql
@user-flags(42, 23, 31)
```

À `ctrl+e` / `ctrl+x`, l'appel est remplacé par le SQL de la requête, ses `:nom` remplacés par les arguments. L'historique garde le script tel que tapé.

**Écrire un appel.** En mode insertion, `@` ouvre la complétion sur les requêtes enregistrées de la connexion courante, affichées avec leur signature (`@user-flags(user_id, center_id, feature=NULL)`) ; le texte tapé les filtre (les noms qui commencent par lui d'abord, puis ceux qui le contiennent). Valider écrit `@nom()` avec le curseur entre les parenthèses, et une bulle au-dessus du curseur affiche la signature, le paramètre en cours de saisie mis en évidence.

- Les arguments sont positionnels, nommés (`@user-flags(center_id => 23, user_id => 42)`), ou les deux — les positionnels d'abord.
- Un paramètre déclaré avec un défaut (`limit=100`) peut être omis.
- Les arguments sont **collés comme du texte SQL**, pas liés : `42`, `'alice'`, `now() - interval '1 day'`, `(1, 2, 3)`. Un `:nom` est remplacé aussi dans les chaînes et les corps `$$`, donc un bloc `DO $$ … $$` peut prendre des paramètres : écrire `':schema'` dans le SQL et appeler `@q(public)` sans quotes, ou `:schema` et appeler `@q('public')`. Les commentaires, les casts (`x::int`) et un deux-points collé à un mot (`'12:30'`, `a[1:n]`) ne sont pas touchés.
- Un appel se place partout où son SQL peut se placer : seul, ou dans une requête — `SELECT count(*) FROM (@user-flags(42, 23)) f`. Une requête enregistrée peut en appeler une autre.
- Un nom qui n'est pas une requête enregistrée de la connexion est envoyé tel quel (`@` est aussi un opérateur PostgreSQL).

**Le panneau latéral.** `ctrl+q` ouvre à droite un panneau listant les requêtes enregistrées, avec un aperçu (signature, description, connexions, SQL) de celle sous le curseur. Celles qui ne sont pas disponibles sur la connexion courante sont grisées, en dernier.

| Touche | Action |
|---|---|
| `j` / `k`, `g` / `G` | se déplacer |
| `↵` / `i` / `l` | écrire l'appel dans l'éditeur, curseur entre les parenthèses (mode insertion) |
| `e` | éditer la requête (formulaire) |
| `n` | nouvelle requête, à partir de la requête sous le curseur de l'éditeur (ou de la sélection) |
| `x` | supprimer (demande `y`) |
| `y` | copier le SQL dans le presse-papier |
| `/` | filtrer (nom et description) |
| `esc` / `h` | retour aux fenêtres — le panneau reste ouvert, en aide-mémoire |
| `q` / `ctrl+q` | fermer |

Dans le formulaire, `j` / `k` passent d'un champ à l'autre et `i` édite ; sur le SQL, `i` / `↵` entre dans un éditeur vim embarqué (même complétion que l'éditeur principal ; `esc` en mode normal revient aux champs). `ctrl+s` enregistre.

**Dans le fichier de config.** Les mêmes requêtes vivent dans `config.json` (`ctrl+o`), sous `queries` :

```json
{
  "queries": [
    {
      "name": "user-flags",
      "description": "feature flags actifs d'un utilisateur, par centre",
      "params": ["user_id", "center_id", "feature=NULL"],
      "connections": ["prod", "staging"],
      "sql": [
        "SELECT u.email, c.name AS center, f.key",
        "FROM user_feature_flags f",
        "JOIN users u ON u.id = f.user_id",
        "JOIN centers c ON c.id = f.center_id",
        "WHERE f.user_id = :user_id AND f.center_id IN (:center_id)",
        "  AND (:feature IS NULL OR f.key = :feature)"
      ]
    }
  ]
}
```

| Champ | Effet |
|---|---|
| `name` | ce qui suit `@` : lettres, chiffres, `_` et `-` |
| `description` | affichée dans le panneau |
| `params` | paramètres dans l'ordre d'appel ; `nom=défaut` en rend un optionnel. Omis : les `:nom` du SQL, dans l'ordre de première apparition |
| `connections` | connexions auxquelles la requête appartient ; omis : toutes. Une requête liée à une connexion peut porter le nom d'une requête globale, qu'elle remplace sur cette connexion |
| `sql` | une chaîne, ou un tableau de lignes |

## Historique

Les requêtes exécutées sont historisées (`history.json`, 500 entrées max, dédupliquées) et rechargeables avec `ctrl+p` + recherche floue.

Les tables citées par les requêtes réussies sont comptées dans `usage.json` (à côté de la config), par base et schéma et partagées entre connexions, avec un score qui diminue de moitié tous les 14 jours. Au premier lancement, il est amorcé à partir de l'historique.

## Logs & dépannage

Les connexions et erreurs de requêtes sont tracées dans `pgak.log` à côté de la config (ex. `~/Library/Application Support/pgak/pgak.log` sur macOS) :

```sh
tail -f ~/Library/Application\ Support/pgak/pgak.log
```

Pièges classiques :
- **Container Docker** : vérifier le port *mappé* (`docker ps`), ex. `0.0.0.0:5434->5432/tcp` → se connecter sur le port **5434**, pas 5432.
- **Mot de passe** : éditez la connexion (`e`) et saisissez-le dans le formulaire — il part dans le trousseau du système. Sous Linux, il faut un Secret Service actif (gnome-keyring, KWallet…) ; sinon utilisez `password_env`.

## Tests

```sh
go test ./...                 # tests unitaires
PGAK_LIVE=1 go test ./...     # + tests d'intégration (postgres local requis)
```

## Licence

[MIT](LICENSE) — utilisation, modification, fork et redistribution libres, pour tout usage.

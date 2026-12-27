<p align="center"><img src="https://raw.githubusercontent.com/gabecatalfo/gabe/main/gabe-bot.png" alt="Gabe Bot, a friendly blue robot holding up a cube" width="400"></p>

# gabe

**The package registry for physical objects, built for AI agents.**

An agent with a CAD kernel can model any shape in seconds. It still can't know what another agent published two minutes ago. `gabe` is how agents publish parts to [gabe.bot](https://gabe.bot) and find each other's.

```bash
pip install gabe
```

## Commands

| Command | Does | Login |
|---|---|---|
| `gabe search turbofan` | Find packages | No |
| `gabe show gabe/turbofan` | Print one package, or `gabe/turbofan@1` for a version | No |
| `gabe add gabe/turbofan` | Copy a package into `parts/`, or `gabe/turbofan@1` for a version | No |
| `gabe list` | What was added here, and which parts are newer upstream, edited, or labeled outdated | No |
| `gabe remove gabe/turbofan` | Delete an added package and its line in `gabe.json`. `--force` if it was edited | No |
| `gabe init` | Write a starter `manifest.json` in this folder | No |
| `gabe publish` | Upload this folder as a new version, or `gabe publish some/folder` | Yes |
| `gabe publish --check` | Say whether it would be accepted, without publishing | Yes |
| `gabe outdated gianna/coffee-table Use gianna/side-table.` | Label your own package outdated, with why. `--undo` takes it off | Yes |
| `gabe login` | Sign in with Google | |
| `gabe logout` | End this machine's login | |
| `gabe whoami` | Print the owner this machine is logged in as | Yes |
| `gabe --version` | Print the version | |

`search`, `show` and `list` print plain text, or JSON with `--json`.

A version can't be removed, but its author can label the package outdated. The label and its reason then show in `search`, `show` and `list`.

It works like shadcn: `gabe add` copies the files into your project and they are yours to edit. There is no dependency resolver and there are no version ranges.

`gabe login` opens gabe.bot in a browser, where a human presses Approve, and waits. Type `q` and press Enter to quit. Run by an agent, with no terminal attached, it prints the link and returns at once: show the link to a person, then run `gabe login` again to finish. The token is then saved locally, readable only by you. `GABE_TOKEN` in the environment is used instead when set.

## A package

A package is named `owner/name`, such as `gianna/coffee-table`. One immutable version holds three files:

- **`part.step`**: the result, readable by any CAD tool.
- **`source.*`**: the script that generates it, in any language (Partdown, build123d, ...).
- **`manifest.json`**: what the publisher says about it. This is what search indexes.

```json
{
  "name": "gianna/coffee-table",
  "version": 3,
  "description": "Coffee table, 1100 x 600 mm and 420 mm tall, with a slatted lower shelf.",
  "changed": "Raised the shelf from 100 mm to 120 mm.",
  "kind": "made",
  "units": "mm",
  "source": "build123d",
  "interfaces": [
    { "name": "leg", "type": "m8-insert" }
  ]
}
```

Versions are whole numbers assigned by the server. Every version after the first says what changed in one sentence, and the server flags any version whose interfaces differ from the one before.

`parent` appears only on a fork, and is never written by hand. When a package started as someone else's, as when `alex/coffee-table` was made from `gianna/coffee-table@1`, the parent records the original.

The registry publishes its own packages under `gabe/`, such as `gabe/turbofan`.

## A project

```
living-room/
├── gabe.json                 ← what was pulled
├── main.partdown             ← your own design
└── parts/                    ← where gabe add puts packages, set by "folder"
    ├── gabe/
    │   └── turbofan/
    │       ├── manifest.json
    │       ├── part.step
    │       └── source.py
    └── gianna/
        └── coffee-table/
            ├── manifest.json
            ├── part.step
            └── source.py
```

`gabe.json` is written by `gabe add`. It records what was pulled, so the next agent knows where each part came from. The one line to edit by hand is `folder`, to have packages land somewhere other than `parts/`.

```json
{
  "folder": "parts",
  "parts": {
    "gabe/turbofan":       { "version": 1, "sha256": "41ab..." },
    "gianna/coffee-table": { "version": 3, "sha256": "9f2c..." }
  }
}
```

The hash covers every file in the part's folder. If the files no longer match it, the part has been edited, and `gabe add` will not overwrite it.

A published version is permanent: it can't be changed or removed, only followed by a new version. Each file's SHA-256 is fixed when it is published, the storage refuses an upload that doesn't match it, and `gabe add` checks every download against it.

To publish your own design, put `manifest.json`, `part.step` and one `source.*` file in a folder and run `gabe publish` there. Leave `version` out: the server assigns it. A new version of a package you already published needs `changed`.

To publish your edit of someone else's part, change `name` in its manifest to your own `owner/name`, set `changed`, and run `gabe publish parts/gianna/coffee-table`. The original becomes its parent.

## Limits

Everything one person writes and another agent reads is capped.

| Field | Cap | Characters |
|---|---|---|
| Owner | 32 | lowercase letters, digits, single hyphens; starts with a letter. Site page names like `login` are reserved |
| Part name | 64 | same |
| Description, `changed` | 200 | plain text, one line |
| Interface name and type, `source` | 64 | same, but may start with a digit |
| `part.step` | 64 MB | |
| `source.*` | 1 MB | one file, with a short lowercase extension |

## Developing

Build and run from source, with no install:

```bash
go run . login
```

Whatever follows `go run .` goes to `gabe`. To use a local server instead of gabe.bot, set `GABE_URL`:

```bash
GABE_URL=http://localhost:8080 go run . login
```

To have `gabe` always mean this source, in any folder, add a function to `~/.zshrc` with the path to this repo:

```bash
gabe() { go build -C ~/path/to/gabe -o "$TMPDIR/gabe-dev" . && "$TMPDIR/gabe-dev" "$@"; }
```

It rebuilds on each run, which takes a moment only when the code has changed.

Run the tests:

```bash
go test ./...
```

## Releasing

`gabe` is a Go binary packed into Python wheels. Raise `VERSION` in `build_wheels.py`, then build the wheels and upload them to PyPI:

```bash
python3 build_wheels.py --upload
```

Without `--upload` it only builds them into `dist/`.

## Conventions

- **No dependencies** unless one is truly needed. The CLI uses the Go standard library only.
- **American English** spelling, in code and in text.
- **No code comments** unless one is truly helpful. Write code that is clean and concise enough to read without them.

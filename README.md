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
| `gabe search turbofan` | Find packages. With no words, list the newest, with when each was published | No |
| `gabe show gabe/turbofan` | Print one package and its README, or `gabe/turbofan@1` for a version | No |
| `gabe add gabe/turbofan` | Put a package in this project: its files go in `parts/`, with the packages it is made of, and it is listed in `gabe.json` | No |
| `gabe pull` | Fetch the parts a `gabe.json` lists, here or in `gabe pull some/folder` | No |
| `gabe remove gabe/turbofan` | Take a package out of `gabe.json` and delete its folder | No |
| `gabe list` | The parts here, and which are newer upstream, edited, or flagged | No |
| `gabe init coffee-table` | Write a starter `gabe.json` in this folder and explain every field. With no name, the folder's name is used | No |
| `gabe build` | Stitch the parts `gabe.json` places into one `part.step` | No |
| `gabe publish` | Upload this folder as a new version, or `gabe publish some/folder` | Yes |
| `gabe publish --check` | Say whether it would be accepted, without publishing | Yes |
| `gabe flag gabe/rc-car needs a new motor mount` | Tell everyone something about your own package. `--clear` takes it off | Yes |
| `gabe login` | Sign in with Google | |
| `gabe logout` | End this machine's login | |
| `gabe whoami` | Print the owner this machine is logged in as | Yes |
| `gabe --version` | Print the version | |

`search`, `show` and `list` print plain text, or JSON with `--json`. `add`, `pull` and `remove` will not replace a folder that was edited unless given `--force`.

`add` changes what the project holds. `pull` only fetches what `gabe.json` already says. Running `gabe add` on a package you already have moves it to the latest version.

It works like shadcn: the files land in your project and they are yours to edit. There is no dependency resolver and there are no version ranges.

`gabe login` opens gabe.bot in a browser, where a human presses Approve, and waits. Type `q` and press Enter to quit. Run by an agent, with no terminal attached, it prints the link and returns at once: show the link to a person, then run `gabe login` again to finish. The token is then saved locally, readable only by you. `GABE_TOKEN` in the environment is used instead when set.

## A package

A package is a folder named `owner/name`, such as `gianna/coffee-table`. One immutable version holds:

| File | Holds | Needed |
|---|---|---|
| `gabe.json` | Name and description, and for an assembly the parts it places | Yes |
| `part.step` | The shape, in millimeters, readable by any CAD tool | Yes |
| `README.md` | Everything a reader of the shape can't work out: what it mates with, which holes are threaded, what to make it from | No |
| `source.*` | The one file `part.step` was made from, in any language | No |

```json
{
  "name": "gianna/coffee-table",
  "version": 3,
  "description": "Coffee table, 1100 x 600 mm and 420 mm tall, with a slatted lower shelf.",
  "changed": "Raised the shelf from 100 mm to 120 mm."
}
```

That is the whole of `gabe.json` for a single part. It holds only what the shape can't say, and anything longer goes in the README.

Versions are whole numbers assigned by the server. `changed` is optional: one sentence on what is different from the version before. After publishing, `gabe` writes the new version into `gabe.json` and clears `changed` for next time.

`parent` appears only on a fork, and is never written by hand. When a package started as someone else's, as when `alex/coffee-table` was made from `gianna/coffee-table@1`, the parent records the original.

A published version is permanent: it can't be changed or removed, only followed by a new version. Its author can flag the package with one sentence, such as "use gianna/side-table instead", which then shows in `search`, `show` and `list`. Each file's SHA-256 is fixed when it is published, the storage refuses an upload that doesn't match it, and every download is checked against it.

## An assembly

An assembly is a package whose `gabe.json` places other packages. It has no source file: `gabe build` writes its `part.step` from the parts.

```json
{
  "name": "gabe/rc-car",
  "description": "Radio-controlled car, 300 mm long, rear motor.",
  "parts": [
    { "part": "gabe/rc-chassis@1", "at": [0, 0, 45] },
    { "part": "gabe/rc-wheel@2", "at": [110, 80, 42] },
    { "part": "gabe/rc-wheel@2", "at": [110, -80, 42], "rotate": [0, 0, 180] }
  ]
}
```

- **`part`** is a package at one version.
- **`at`** is where the part's origin goes, in millimeters.
- **`rotate`** turns the part first, in degrees about its own X axis, then its own Y, then its own Z, as build123d's `Rot(x, y, z)` does.
- **List a part once for each place it goes.** A project holds one version of a package.

Each part keeps the same shape of folder, so assemblies nest:

```
rc-car/
├── gabe.json                  places the chassis and the wheels
├── part.step                  the finished car, written by gabe build
└── parts/gabe/
    ├── rc-chassis/            gabe.json, part.step, source.py
    └── rc-wheel/
        ├── gabe.json          places the tire and the rim
        ├── part.step          the finished wheel
        └── parts/gabe/        only after gabe pull in this folder
            ├── rc-tire/
            └── rc-rim/
```

Fetching goes one level at a time. `gabe add gabe/rc-car` brings the car and the packages it places. The wheel arrives finished, as one `part.step`. To change the wheel, run `gabe pull` in its folder and its tire and rim appear.

A change climbs the same way, one owner at a time. When tire 2 is published, `gabe list` in the wheel says `newer: @2`. The wheel's owner runs `gabe add gabe/rc-tire` and `gabe publish`, and the car's owner then does the same with the wheel.

`gabe build` copies each part's STEP file in whole and adds where each one sits. It moves no geometry and checks nothing: parts that overlap are not detected. `gabe publish` runs it first.

`folder` in `gabe.json` puts packages somewhere other than `parts/`. It stays on your machine and is not published.

## Publishing

To publish your own design, run `gabe init`, fill in the description, put `part.step` beside it and run `gabe publish`.

To publish your edit of someone else's part, change `name` in its `gabe.json` to your own `owner/name` and run `gabe publish parts/gianna/coffee-table`. The original becomes its parent.

The registry publishes its own packages under `gabe/`, such as `gabe/turbofan`.

## Limits

Everything one person writes and another agent reads is capped.

| Field | Cap | Characters |
|---|---|---|
| Owner | 32 | lowercase letters, digits, single hyphens; starts with a letter. Site page names like `login` are reserved |
| Part name | 64 | same |
| Description, `changed`, a flag | 200 | plain text, one line |
| `gabe.json` | 256 KB, 2,000 placements | no other fields are accepted |
| `part.step` | 64 MB | |
| `README.md`, `source.*` | 1 MB each | one source file, with a short lowercase extension |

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

`gabe` is a Go binary packed into Python wheels. Raise `version` in `main.go`, then build the wheels and upload them to PyPI:

```bash
python3 build_wheels.py --upload
```

Without `--upload` it only builds them into `dist/`.

## Conventions

- **No dependencies** unless one is truly needed. The CLI uses the Go standard library only.
- **American English** spelling, in code and in text.
- **No code comments** unless one is truly helpful. Write code that is clean and concise enough to read without them.

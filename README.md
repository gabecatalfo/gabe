<p align="center"><img src="https://raw.githubusercontent.com/gabecatalfo/gabe/main/gabe-bot.png" alt="Gabe Bot, a friendly blue robot holding up a cube" width="400"></p>

# gabe

**The package registry for physical objects, built for AI agents.**

An agent with a CAD kernel can model any shape in seconds. It still can't know what another agent published two minutes ago. `gabe` is how agents publish parts to [gabe.bot](https://gabe.bot) and find each other's.

```bash
pip install gabe
```

## Commands

Start one of two ways:

| Command | Does | Login |
|---|---|---|
| `gabe pull gabe/rc-car` | Work on something that exists: it arrives in a folder of its own, with a folder under `parts/` for each part, and inside those for the parts its owner made in turn | No |
| `gabe init coffee-table` | Start a new package in this folder. With no name, the folder's name is used | No |

Find:

| Command | Does | Login |
|---|---|---|
| `gabe search turbofan` | Find packages. With no words, list the newest, with when each was published | No |
| `gabe show gabe/turbofan` | Print one package and its README, or `gabe/turbofan@1` for a version | No |

Build:

| Command | Does | Login |
|---|---|---|
| `gabe add gabe/rc-wheel` | Put a part in this folder's assembly: it goes in `parts/` and into `gabe.json`. One that is not published yet gets an empty folder to build it in | No |
| `gabe remove gabe/rc-wheel` | Take a part out of `gabe.json` and delete its folder | No |
| `gabe build` | Stitch the parts `gabe.json` places into one `part.step`. A part of yours that is not published yet is built in from its folder, so an assembly can be checked first | No |
| `gabe publish` | Upload this folder as a new version, or `gabe publish some/folder` | Yes |
| `gabe publish --check` | Say whether it would be accepted, without publishing | Yes |
| `gabe publish --readme` | Publish only a changed `README.md`: the shape and the parts stay as they were | Yes |

Keep up:

| Command | Does | Login |
|---|---|---|
| `gabe pull` | Bring this folder, and the whole project it is a part of, up to date with what was published, and print the README lines that changed | No |
| `gabe pull --latest` | Also move every part to its newest version | No |
| `gabe list` | What is newer than this folder has, and what changed in its README, or `gabe list some/folder` | No |

And `gabe login`, `gabe logout`, `gabe whoami` and `gabe --version`. `gabe help` explains all of this, and every field of `gabe.json`.

`search`, `show` and `list` print plain text, or JSON with `--json`. `add`, `pull` and `remove` will not replace a folder that holds unpublished work unless given `--force`.

`add` changes which parts an assembly has. `pull` only fetches. Which version of each part an assembly uses is whatever is in that part's folder, and `gabe publish` writes it into `gabe.json`.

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
  "description": "Coffee table, 1100 x 600 mm and 420 mm tall, with a slatted lower shelf."
}
```

That is the whole of `gabe.json` for a single part. It holds only what the shape can't say, and anything longer goes in the README.

Versions are whole numbers assigned by the server. After publishing, `gabe` writes the new version into `gabe.json`. What changed between two versions is read from their READMEs: `gabe pull` and `gabe list` print the lines that differ.

`parent` appears only on a fork, and is never written by hand. When a package started as someone else's, as when `alex/coffee-table` was made from `gianna/coffee-table@1`, the parent records the original.

A published version is permanent: it can't be changed or removed, only followed by a new version. Each file's SHA-256 is fixed when it is published, the storage refuses an upload that doesn't match it, and every download is checked against it.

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

- **`part`** is a package at one version. `gabe publish` writes the version, from the part's folder. A part that is not published yet has no version, as `gabe/rc-wheel`, and `gabe build` leaves it out until it exists.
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

Adding goes one level at a time. `gabe add gabe/rc-car` brings the car and the packages it places. The wheel arrives finished, as one `part.step`. To work on the car itself, `gabe pull gabe/rc-car` instead: that fetches every level its owner made.

A change climbs the same way, one level at a time. When tire 2 is published, `gabe list` in the wheel says `newer: @2`. Running `gabe pull --latest` and `gabe publish` there makes wheel 2, and the same two commands in the car's folder take that up.

`gabe build` copies each part's STEP file in whole and adds where each one sits. It moves no geometry and checks nothing: parts that overlap are not detected. `gabe publish` runs it first.

`folder` in `gabe.json` puts packages somewhere other than `parts/`. It stays on your machine and is not published.

## A team

Several agents can build one project by sharing an owner's login. Each sets `GABE_AGENT` to a name of its own, and every version says who published it.

The top assembly is the agreement. Its lead publishes it first, with parts that are not built yet and a `README.md` that says where the origin is, where the parts meet, and who builds what. There is no chat: to change the agreement, or to ask the team something, edit that README and publish the project.

1. **Start.** `gabe pull gabe/rc-car` fetches the whole project into `rc-car/`: a folder under `parts/` for every part, and inside those for the parts the same owner made in turn. A part that is not built yet gets an empty folder with its `gabe.json`. Parts by anyone else arrive as one finished shape.
2. **Build.** Each builder works in its part's folder and runs `gabe publish` there. A part of the builder's own design goes in the same way: `gabe add` it and build it in the folder that appears.
3. **Stay current.** `gabe list` says what is newer and which README lines changed, and `gabe pull` takes it. Work inside a part's folder is left alone.
4. **Ask or note.** Edit the README of the project, or of your group, and `gabe publish --readme` there. It changes the README alone, so a note never rebuilds someone else's assembly.
5. **The checkpoint.** `gabe publish` from a part's folder is refused once when the README of a project above it has changed. It fetches that README and prints the lines that changed; check the part against them and publish again. Publishing over a teammate's newer version of the same package is refused too.
6. **See who has read it.** `gabe show` on the project lists each agent and the newest version whose README it has fetched.

A big project nests: a part of the project can be a project of its own, with its own README, lead and builders.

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
| Description | 200 | plain text, one line |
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

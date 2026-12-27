# facet

Pages of keys on an Elgato Stream Deck, in the colors of your desktop, from one small file.

| | |
|---|---|
| ![Home](assets/home.png) | ![Music](assets/music.png) |
| ![Sound: bars that run across keys](assets/sound.png) | ![Games, played last](assets/games.png) |
| ![System](assets/system.png) | ![One fader for each app](assets/per-app.png) |

- **You can read it at a glance.** A raised tile is a button. A tile with a line under its name opens a
  page. Text without a tile only tells you something. The accent color is on. Red is muted, recording or live. Yellow waits
  for you.
- **Bars and faders.** A bar runs across keys: tap its left half for less and its right half for more, by 5 at the ends
  and by 1 in the middle, or hold it and let go where it sounds right.
- **It follows the desktop.** The colors fade with your theme, the page of an app opens with the app, and a locked
  screen locks the deck too.
- **Built in:** sound with one fader for each app, music, Minecraft with Prism Launcher, Steam, OBS, Vesktop, processor,
  memory and graphics cards.
- **Any program is a source.** Print a line of JSON and a key shows it.
- 2500 icons of [Lucide](https://lucide.dev/icons) and 3400 of [Simple Icons](https://simpleicons.org) by name.
- One Go program without cgo. Linux only. It speaks to the MK.2, the 15-key deck of 2019, the XL and the Stream Deck +.

> [!NOTE]
> facet is new. It is tested on a simulated MK.2, XL and +. The file format can still change before version 1.0.

## Try it without a deck

```sh
nix run github:0mega24/facet -- sim
```

Open the address that it prints. The keys work: `--model xl` and `--model plus` show the other decks.

## Install

With Nix and Home Manager:

```nix
# flake.nix: inputs.facet.url = "github:0mega24/facet";
{
  imports = [ inputs.facet.homeManagerModules.default ]; # in NixOS: inputs.facet.nixosModules.default for the udev rule
  programs.facet = {
    enable = true;
    settings = {
      pages.home.rows = [ [ "@music" "@sound" ] [ "lock" ] ];
      keys.lock = {
        icon = "lock";
        label = "Lock";
        press = "run loginctl lock-session";
      };
    };
  };
}
```

The build checks every page, so a typing error never reaches the deck.

Without Nix: `go install github.com/0mega24/facet/cmd/facet@latest`, then give your user the device:

```
# /etc/udev/rules.d/70-facet.rules
KERNEL=="hidraw*", SUBSYSTEM=="hidraw", KERNELS=="*:0FD9:*", TAG+="uaccess"
```

facet uses `pactl` for sound, `playerctl` for music, `wl-copy` for the clipboard and `wtype` for keystrokes, when they are there.

Text that its own fonts do not have, such as Japanese, Chinese or Korean, comes from the font in `FACET_FONT` or from one
that `fc-list` finds. The Nix package has one.

## Discord

With [Vesktop](https://github.com/Vencord/Vesktop), the deck mutes, deafens, turns the camera on and hangs up as it is.
The Vencord plugin in `vencord/` tells it the rest: the channel, who speaks, who is muted, who calls, and mentions. Then
Mic mutes you where the others see it; hold it to mute all sound.

Vencord builds its plugins in, so build it with this one:

```sh
nix build github:0mega24/facet#vencord -o ~/.local/share/facet-vencord
```

In Vesktop: Settings, Vesktop Settings, Developer Options, "Vencord Location", choose that folder, restart. In a Nix config:

```nix
(pkgs.vesktop.override {
  withSystemVencord = true;
  vencord = pkgs.callPackage "${inputs.facet}/nix/vencord.nix" { };
})
```

Without Nix, copy `vencord/` to `src/userplugins/facet` of a Vencord checkout and run `pnpm build`.

The plugin only reads. The names go to a file in `$XDG_RUNTIME_DIR` that only you can open, and the deck shows none of
them on a locked screen.

## Spotify likes

The Like key on the Music page shows whether you like this song, and a tap changes that. It uses Spotify's web API with
an app of your own:

1. Make an app at [developer.spotify.com/dashboard](https://developer.spotify.com/dashboard): any name, the redirect URI
   `http://127.0.0.1:8473/callback`, and "Web API". Spotify wants a Premium account for this.
2. Run `facet spotify CLIENT-ID` with the Client ID of that app and say yes in the browser.

facet asks once for each song. The login stays in `~/.local/state/facet/spotify.json`, which only you can open, and it
reaches only your likes.

## Your own pages

`~/.config/facet/config.toml`:

```toml
[pages.mine]
title = "Mine"
icon = "star"
rows = [
  ["prev", "play", "next"],
  ["sound:4"],
  ["cpu:2", "", "lock"],
]

[keys.lock]
icon = "lock"
label = "Lock"
press = "run loginctl lock-session"
hold = "run systemctl suspend"
```

Save, and the deck changes. With a fault, the old pages stay and facet names the line:

```
config.toml:7: there is no key "pley"
```

A page is three rows of four keys. The column at the left stays on every page. `""` is an empty key, `sound:4` is a bar
of four keys, and `@mine` is the key that opens the page `mine`. A page or key with the name of a
[built-in one](internal/config/builtin.toml) replaces it. [examples/config.toml](examples/config.toml) is a full desk.

### Keys

| Setting | |
|---|---|
| `type` | `button`, `readout`, `slider`, `fader`, `graph` or `progress` |
| `icon` | a Lucide name, `filled/<name>` for one that is filled, `brand/<name>` of Simple Icons, or a PNG next to the file |
| `label`, `value`, `badge`, `picture` | text with `{values}` in it; a readout can have some keys, such as `track:3`, and a long text runs through them |
| `tint` | a picture whose main color the key has, instead of that of the wallpaper |
| `press`, `hold` | actions; a hold is 0.6 s |
| `on` | a condition: the key has the accent; a long text of a readout runs only while it is true |
| `needs` | a condition: without it, the key is gray |
| `states` | `[{ when = "audio.mic_muted", icon = "mic-off", label = "Muted", look = "red" }]`: the first that is true changes the key |
| `from` | a list, such as `audio.apps`: one key for each item, with `{item.name}` |
| `set` | slider and fader: the action with `{to}` |
| `level`, `whole` | progress: the values of the line, with `label` at its start and `value` at its end; while `on` is true, small bars dance where it is |
| `hear` | progress: the app whose sound moves the bars, from low to high; facet hears only that app, only while the key shows |
| `confirm` | a press shows a check mark |
| `repeat` | a hold presses again and again |
| `guest` | a condition: the key stands on Home while it is true |

### Actions

| | |
|---|---|
| `run <command>` | a shell command; values in it are quoted |
| `page <name>` | opens a page |
| `app <id> <command>` | goes to the next window of an app, or starts it |
| `keys ctrl+shift+z` | types; more chords with spaces |
| `send <source> <words>` | talks to a source: `send audio mic-mute` |

### Conditions and values

`audio.muted`, `!audio.muted`, `obs.scene=Desk`, `audio.output~headphones` (contains), `system.cpu>90`, and more of them
with ` and `. `facet values` prints all that you can use. `{media.position|time}`, `{x|since}`, `{x|ago}` and `{x|size}`
show numbers as people write them.

### Pages that open by themselves

```toml
[pages.krita]
title = "Krita"
icon = "brand/krita"
follow = ["*krita"]
rows = [["undo", "redo"], ["brush", "eraser"]]
```

A page that you open by hand stays until you press Home.

### The wallpaper on the deck

```toml
[deck]
saver = "backdrop"

[pages.backdrop]
title = "Backdrop"
icon = "wallpaper"
rows = [[], ["", "hour", "minute"]]
picture = "~/Pictures/wallpaper.jpg"   # JPEG, PNG or WebP; or a value, such as "{shell.wallpaper}"
```

`@backdrop` turns the whole deck into a window on the picture, with a clock on it; leave out `rows` for the picture alone. Any key brings the keys back. As the `saver`, the page
takes over a locked deck after 10 seconds, as dark as the page `locked`, and the picture drifts slowly; a press shows the page `locked` again.

A page with `art = "{music.cover}"` has that picture behind the first three keys of its first three rows, faded at the edges.
Buttons on it are only an icon.

## Sources

```toml
[sources.printer]
run = "~/bin/printer-status"   # prints lines such as {"percent": 62}

[sources.shell]
file = "~/.local/state/shell/state.json"   # JSON or TOML, read again when it changes

[theme]
from = "shell.colors"   # {"accent": "#5c89bd", "background": "#161418", ...}
picture = "~/Pictures/wallpaper.jpg"   # optional: runs softly behind all keys

[keys.print]
type = "readout"
value = "{printer.percent}%"
label = "printed"
```

`send printer stop` writes the line `stop` to the program. If it ends, facet starts it again.

A folder in `~/.config/facet/plugins` with a `facet.toml` is a plugin: sources, keys, pages and icons together.
[examples/plugins/weather](examples/plugins/weather) has a few lines of TOML and a shell script.

### The desktop

`[desktop] source = "shale"` follows the [shale](https://github.com/0mega24/shale) compositor. For another one, name a
source of your own that prints `app` (the id of the focused app), `fullscreen`, `private`, `locked` and `awake`.
While it says `locked`, or nothing at all, the deck shows only the page `locked`. While `awake` is false, it is dark.

## From scripts

```sh
facet put build --value 62% --label build --for 10m   # a guest on Home
facet page music
facet do "send audio mute"
facet preview pictures/                               # a PNG of every page
facet check                                           # faults in your file
facet try                                             # walks you through every key on the real deck
```

## Other decks

The XL shows a page, a second page beside it and the sound bar below. The dials of the + take the work of the left
column.

| | |
|---|---|
| ![XL](assets/xl.png) | ![Stream Deck +](assets/plus.png) |

## Build

`make` lists the targets. `make live` runs your checkout on your real deck until Ctrl+C. `make test` presses keys on a fake deck that checks every report as strictly as the
[protocol](https://docs.elgato.com/streamdeck/hid/general). `make test deck` does it in a VM where the kernel shows the
fake deck as a USB device.

MIT, and GPL-3.0-or-later for the Vencord plugin in `vencord/`. The fonts have their own licenses in [internal/draw/fonts](internal/draw/fonts).

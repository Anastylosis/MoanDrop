# Shell integration

Right-click a video → find subtitles, without opening a terminal. Files
in [`contrib/`](../contrib/).

**Linux**

- App launcher (`Exec=moandrop %f` — opens the GUI preloaded with that
  file):
  ```sh
  cp contrib/linux/moandrop.desktop ~/.local/share/applications/
  update-desktop-database ~/.local/share/applications/
  ```
- Nautilus script (headless: fingerprints, writes the sidecar, and
  reports the result with `notify-send`; works from Nemo and Caja too):
  ```sh
  mkdir -p ~/.local/share/nautilus/scripts
  cp contrib/linux/moandrop-match.sh ~/.local/share/nautilus/scripts/
  chmod +x ~/.local/share/nautilus/scripts/moandrop-match.sh
  ```
  The desktop entry names `Icon=moandrop` — the deb/rpm/AUR packages
  install it; for a manual install copy `internal/ui/icon.png` to
  `~/.local/share/icons/hicolor/256x256/apps/moandrop.png`. Right-click
  one or more videos → Scripts → moandrop-match.sh. Set
  `MOANDROP_LANG` (e.g. in the script itself, or your shell profile
  before launching the file manager) to change the language from the
  `en` default.

**Windows**

- Run `contrib\windows\install-context-menu.ps1` (per-user, no admin
  needed) — it finds `moandrop.exe` next to itself, or pass
  `-ExePath <path>`. `uninstall-context-menu.ps1` removes it.
- Prefer not to run scripts? Edit the path placeholder in
  `contrib\windows\install-context-menu.reg` and double-click it;
  `uninstall-context-menu.reg` removes it.
- Adds "Find subtitles (MoanDrop)" for `.mp4 .m4v .mkv .avi .wmv .flv
  .mov .mpg .mpeg`, running `moandrop.exe "%1"` — the GUI, preloaded
  with that file. On Windows 11 the entry lands under **Show more
  options** — the modern top-level menu needs an MSIX-packaged app, out
  of scope here.

**macOS**

Best-effort, no installer: see [`contrib/macos/README.md`](../contrib/macos/README.md) for an
Automator Quick Action that wraps the CLI.

# Listenbox: YouTube to podcast

**Turn a YouTube channel or playlist into a podcast RSS feed for Apple Podcasts,
Spotify, Pocket Casts and any podcast app.**

[Listenbox](https://listenbox.app/) imports your YouTube back catalog as podcast
episodes, keeps new videos syncing, and hosts your audio or video podcast and
its RSS feed. This repository is the open-source Listenbox client: the desktop
app that runs YouTube imports on your Mac or Windows PC, and the `listenbox` CLI
for terminals, scripts and AI agents with a shell. The client downloads and
prepares recordings on your computer, then uploads them to Listenbox.

You need a [Listenbox account and a paid hosting plan](https://listenbox.app/pricing/),
and a public YouTube channel or playlist you have the rights to publish.

## Quick start

**Desktop app:** download it for an Apple Silicon Mac or a Windows 11 PC from
[listenbox.app/download](https://listenbox.app/download/) or the
[latest release](https://github.com/listenbox/client/releases/latest). Sign in,
choose **Import from YouTube** and paste your playlist or channel URL.

**CLI:** build it from this repository (see [Development](#development)), then
sign in, import, and keep syncing:

```sh
listenbox login
listenbox import 'https://www.youtube.com/@your-channel/videos'
listenbox youtube sync --watch
```

`listenbox import URL` creates a podcast from a public YouTube video, playlist
or channel, or from an RSS feed. `listenbox youtube sync --watch` checks for new
videos straight away, then hourly, until you stop it. Submit the podcast's RSS
feed to Apple Podcasts and Spotify once; after approval, they pick up new
episodes from it. The
[YouTube import guide](https://listenbox.app/guides/import-youtube-as-a-podcast/)
covers the whole workflow.

The CLI also gives AI agents with a shell the commands you use to create
podcasts, upload recordings, manage episodes and read analytics. Uploads stay
drafts for review unless you publish them. To manage Listenbox from Claude or
ChatGPT without a shell, connect its
[MCP server](https://listenbox.app/guides/connect-an-mcp-client/).

[CLI commands](crates/cli/README.md) ·
[Desktop app](crates/desktop/README.md) ·
[Shared sync engine](crates/sync-engine/README.md)

## Development

Install [Mise](https://mise.jdx.dev/), initialize Git submodules recursively,
then run `mise install --locked` and `moon run client:check`.
[mise.toml](mise.toml) pins Go, Node, Aube, Bun, Moon, ShellCheck and
the native build tools. Mise only provisions tools; every task belongs to Moon.
The parent workspace's Mise config is inherited when working in its submodule.
This checkout repeats shared pins so it also builds independently.

Go tools, including MyGo, OASmith and golangci-lint, are pinned in `go.mod` and
invoked with `go tool`. Code generation reads the committed public API
contract in [contracts/public.yaml](contracts/public.yaml); it needs no private
specification sources and never downloads a contract from a running API.
Generated SDK and configuration code stay
Git-ignored and are rebuilt before compilation.

The CLI and desktop share Go code, tailscale/sqlite, an Atlas declarative
schema, buke/quickjs-go with the real YouTube.js bundle, and astiav with static
FFmpeg/OpenH264. End users need no Go, Node or FFmpeg installation.
`client:youtubejs-bytecode` compiles the generated YouTube.js bundle with the
pinned native QuickJS library before building either client, so each process can
load it without recompiling JavaScript at startup.

### Platform prerequisites

- **macOS:** Xcode with macOS components and Command Line Tools. The selected
  Apple SDK supplies Clang and the system C++ runtime; Mise supplies CMake,
  Ninja, Make, pkg-config and other native build CLIs.
- **Linux (Ubuntu 24.04):** `build-essential`, `libasound2-dev`, `libfontconfig1-dev`, `libwayland-dev`,
  `libxkbcommon-dev`, `libxkbcommon-x11-dev`, `libxcb1-dev`, `libx11-xcb-dev`,
  `libx11-dev`, `libegl1-mesa-dev`, and `libvulkan-dev`.
- **Windows:** MSYS2 CLANG64 (x64) or CLANGARM64 (ARM64), with its
  `mingw-w64-clang-x86_64-toolchain` or `mingw-w64-clang-aarch64-toolchain`
  group and matching `pkgconf` package, plus MSYS `make`, `diffutils`, `tar`,
  `xz` and `openssl`. x64 additionally needs `mingw-w64-clang-x86_64-nasm`.
  Set `MSYS2_LOCATION` before provisioning the scoped Mise environment.
  Use a host-native Go toolchain; release builds run on each architecture.

MyGo builds bundles and native executable resources. macOS release packaging
uses its Developer ID signing and notarization support. Windows retains the
existing Inno Setup installer identity for upgrades from previous releases.
See [native updates](docs/native-updates.md).

## License

The Listenbox client is free software: you can redistribute it and/or modify it
under the terms of the GNU General Public License as published by the Free
Software Foundation, either version 3 of the License, or (at your option) any
later version (`GPL-3.0-or-later`); see [LICENSE](LICENSE). It is distributed
WITHOUT ANY WARRANTY. Bundled and adapted third-party code keeps its own
licenses, listed in [THIRD-PARTY-NOTICES.txt](THIRD-PARTY-NOTICES.txt).

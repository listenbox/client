# Listenbox CLI

Publish and manage podcasts on [Listenbox](https://listenbox.app/) from your
terminal, scripts, or any agent with a shell.

## Quick start

Sign in, find your podcast, and upload a recording as a draft:

```sh
listenbox login
listenbox shows list
listenbox episodes create --show field-notes \
  --title "What the river remembers" \
  --file ./episode-42.mp4 \
  --publication draft
```

Use `--publication publish` to publish once processing finishes. Draft is the
default. Successful uploads print the episode title, whether it is a draft or
published, and its Listenbox link.

To publish a draft you have looked over, pass its ID, or repeat the
`episodes create` command that uploaded it with `--publication publish`:

```sh
listenbox episodes publish --episode ep_0123456789abcdef
```

## Command reference

Run `listenbox --help` or append `--help` to any command for its options.
Replace uppercase placeholders with your values; square brackets mark optional
arguments.

| Command | Purpose |
| --- | --- |
| `listenbox login` | Authorize through your browser. |
| `listenbox auth status` | Inspect the current authorization. |
| `listenbox auth logout` | Remove the credential shared with the desktop app. |
| `listenbox import [--slug SLUG] [--team TEAM] URL` | Create a podcast from RSS or a public YouTube video, playlist, or channel. |
| `listenbox shows list [--json]` | List accessible podcast slugs; `--json` prints each podcast's details, including its artist, website, explicit-content declaration and Apple Podcasts categories. |
| `listenbox shows update --show SLUG [--title TITLE] [--description TEXT] [--artwork FILE] [DETAILS]` | Update supplied fields; omitted metadata and feed-specific overrides are preserved. |
| `listenbox shows create --title TITLE --slug SLUG --type TYPE --language LANGUAGE [--artwork FILE] [DETAILS]` | Create an audio or video podcast. |
| `listenbox shows order --show SLUG [--episode ID]...` | Read feed order, or move the supplied episodes to the front in sequence. |
| `listenbox shows analytics --show SLUG [--days N \| --from YYYY-MM-DD --to YYYY-MM-DD] [--json]` | Read downloads, counted following the IAB Tech Lab Podcast Technical Measurement Guidelines v2.3, with consumers, top episodes, countries, apps, and devices. |
| `listenbox youtube sync [--show SLUG] [--watch]` | Sync all eligible YouTube shows across all teams, or one saved source. |
| `listenbox shows delete --show SLUG --yes` | Delete a podcast. |
| `listenbox episodes list --show SLUG [--limit N]` | List episode IDs across all pages. |
| `listenbox episodes create --show SLUG --title TITLE --file FILE [--description TEXT] [--transcript TEXT \| --transcript-file FILE] [--publication MODE] [--published-at DATE] [--guid GUID]` | Upload a recording as a draft or publish it when ready. |
| `listenbox episodes update --episode ID [--file FILE] [--title TITLE] [--description TEXT] [--transcript TEXT \| --transcript-file FILE] [--published-at DATE] [--guid GUID]` | Replace the recording or update supplied episode fields; the rest is preserved. |
| `listenbox episodes publish --episode ID` | Publish a draft. |
| `listenbox episodes delete --episode ID --yes` | Delete an episode. |
| `listenbox members list [--show SLUG]` | List members and pending invitations. |
| `listenbox members invite --email EMAIL --role ROLE [--show SLUG]` | Invite a team or podcast member. |
| `listenbox members role --member USER_ID --role ROLE [--show SLUG]` | Change a member's access. |
| `listenbox members remove --member USER_ID --yes [--show SLUG]` | Remove a member. |
| `listenbox youtube cookies import FILE` | Seed or replace the shared YouTube session from a Netscape export. |
| `listenbox youtube cookies remove` | Remove the shared YouTube session. |

- `TYPE` is `audio` or `video`; `LANGUAGE` uses a code such as `en` or `en-US`.
  Artwork must be a square JPEG or PNG, 1400–3000 pixels per side.
- `DETAILS` are what podcast apps and directories show: `--artist NAME`,
  `--website URL`, `--explicit` (or `--explicit=false` for clean),
  `--category CATEGORY[/SUBCATEGORY]`, and `--apple-podcasts-url URL` and
  `--spotify-url URL`. Repeat `--category` in order, primary first, with names
  from [Apple's list](https://podcasters.apple.com/support/1691-apple-podcasts-categories),
  such as `--category "Religion & Spirituality/Christianity"`; the list replaces
  the current categories and `--category ""` clears them. An empty `--website`
  clears it.
- `shows update` requires at least one field and accepts any combination; it
  also takes `--slug`, `--language`, and `--contact-email`. `--image` is an alias
  for `--artwork`. Description whitespace is trimmed; `--description ""` clears it.
- `MODE` is `draft` or `publish`. Uploads accept `.mp3`, `.m4a`, `.wav`,
  `.flac`, `.mp4`, `.m4v`, and `.mov`.
- `--published-at` and `--guid` keep an episode from another host the same
  episode in podcast apps, instead of a new one. `DATE` is when it first came
  out: a past ISO 8601 date and time with its timezone, such as
  `2019-03-05T10:00:00Z` or `2019-03-05T10:00:00-05:00`. `GUID` is the text of
  the episode's `<guid>` in the old RSS feed; no other episode of the podcast may
  have it. `episodes create` publishes the episode with both from the start.
- A published draft keeps its `--published-at` date and `--guid`; one without a
  date gets the current one. `episodes publish` refuses a draft whose recording
  is still processing or failed to process. Repeating `episodes create` with the
  same file and podcast on the same computer finds the episode that file already
  became, with the title and description it has; `--publication draft` never
  takes a published episode back.
- `episodes update` requires at least one of `--file`, `--title`, `--description`,
  `--transcript`, `--transcript-file`, `--published-at`, or `--guid`. Pass `--transcript ""` or
  `--description ""` to clear that field. Transcripts may be plain text, WebVTT,
  or SRT and are published in the episode's RSS feed via `<podcast:transcript>`.
- `episodes update --file` replaces the recording. The episode stays the same one
  in podcast apps and plays its old recording until the new one is processed. An
  episode with video takes only another video.
- `ROLE` is `read` or `write`. Omit `--show` to manage team membership.
- `--limit` controls the episode page size (1–500, default 100), not the total
  number of results.
- Podcast slugs use lowercase letters, numbers, and single hyphens. Episode IDs
  come from `episodes list`; user IDs come from `members list`.

## YouTube import and sync

```sh
listenbox import --slug field-notes 'https://www.youtube.com/playlist?list=PLAYLIST_ID'
listenbox import --slug channel-notes 'https://www.youtube.com/@your-channel/videos'
listenbox youtube sync
listenbox youtube sync --show field-notes
listenbox youtube sync --watch
```

Import creates a new podcast in the team your authorization belongs to. Pass
`--team` with a team ID or name to put a YouTube import in another team you can
edit, as the desktop app's import picker does; an unknown team lists the ones
you can choose. Bare `youtube sync` discovers every writable YouTube import across all teams and syncs shows with an active paid plan, just like desktop. Use `--show SLUG` to restrict a run to one podcast. Watch mode discovers the catalog again on each scan, including newly imported shows.
Synchronization requires an active paid plan; CLI YouTube imports create video
podcasts. Watch mode syncs immediately, then hourly in the foreground, until
Ctrl+C or SIGTERM. The engine stops admission, drains current writes, and saves interrupted sync work for the next run. Ctrl+C exits with status 130.

In a terminal, a compact footer tracks imported and not-imported episode counts, the queue, active stages, and transfer rates. Totals grow as sources are read; already published episodes count as imported. Each **Not imported** episode stays above the footer with its show, YouTube URL, and failure reason. Redirected output uses plain text with one record per failure and a count summary for each successful show. Successful sibling shows continue if another show fails. A one-shot run exits nonzero for a show-level failure; watch mode keeps checking hourly. Skipped episodes are reported without failing otherwise successful syncs.

Build and run the CLI against production directly from this repository:

```sh
moonx cli:prod -- youtube --help
moonx cli:prod -- youtube sync
moonx cli:prod -- youtube sync --show field-notes --watch
```

`moon run cli:prod -- …` also works. Moon requires `--` before CLI arguments.
The target uses Go with production profile selection and `config/prod.yaml`,
including the production API/dashboard origins and the persistent profile shared
with desktop. An explicit `LISTENBOX_PROFILE_DIR` override still selects a
different profile. Go reuses compiled artifacts on subsequent runs.

Once Moon has prepared the native dependencies and generated code, the equivalent command from `apps/client` is:

```sh
mise exec -- go run '-ldflags=-X github.com/listenbox/client/crates/sync-engine.Production=1' ./crates/cli --config config/prod.yaml youtube sync
```

Use `moon run cli:build-release` when you need an optimized release binary.

A complete source scan can remove episodes whose videos were removed from the
source. Playlist sync also restores source order. See the
[YouTube import guide](https://listenbox.app/guides/import-youtube-as-a-podcast/)
for the publishing workflow.

## Seed YouTube cookies

If YouTube asks you to sign in, export your session as a Netscape `cookies.txt`
file using the
[private-session export guide](https://listenbox.app/help/youtube-sign-in/#1-export-youtube-cookies).
Keep the complete header and tab-separated rows; JSON and copied HTTP Cookie
headers are not accepted.

Import the file with the production CLI, then sync your existing podcast:

```sh
listenbox youtube cookies import /path/to/cookies.txt
listenbox youtube sync --show field-notes
```

Importing cookies does not require a Listenbox login. The export seeds the
[sync engine's persistent cookie jar](../sync-engine/README.md#shared-youtube-cookie-jar);
it is not a file you need to supply on every run. You can delete the export
after a successful import. YouTube's subsequent cookie updates are saved
automatically.

**Production CLI and desktop share this jar for the same OS user.** Cookies
imported here are available to the desktop's next sync. Saving cookies in
**Settings → YouTube** makes them available to the CLI too. Importing a fresh
export replaces the session for both apps.

To return both apps to anonymous YouTube access:

```sh
listenbox youtube cookies remove
```

Cookies stay on your computer and are sent only to YouTube. Keep exported
sessions private. If YouTube requests sign-in again, import a fresh export.

## Configuration

The CLI and desktop share their profile, including Listenbox authorization,
YouTube cookies, and resumable sync work. See the
[profile locations](../sync-engine/README.md#profiles) for each platform.

Both read `config.yaml` from that profile. The global `--config PATH` option
selects another configuration file without changing the profile:

```sh
listenbox --config /path/to/config.yaml shows list
```

Release defaults are:

```yaml
api_origin: https://v1.listenbox.app
dashboard_origin: https://web.listenbox.app
```

`LISTENBOX_PROFILE_DIR` overrides the entire profile. To keep sharing, both
apps must use the same directory. By default, debug builds use a separate
development profile, so a debug CLI does not seed the production apps.

<p align="center">
  <img src="views/static/brand/gorgon-mark.svg" alt="Gorgon logo" width="120">
</p>

# Gorgon

**Gorgon** is a self-hosted media automation tool for tracking and managing TV shows.

Built in **Go** with a **HTML + HTMX** frontend, Gorgon allows users to automatically search, monitor, and organize episodes through a web interface. It integrates with torrent clients and indexers to automate the download and organization of content. Similar to projects like Sonarr or Pymedusa.

![Today page with recently downloaded episodes](.github/screenshots/today.jpg)

---

## 📸 Screenshots

| Library | Calendar |
| --- | --- |
| ![Library with posters and download progress for each show](.github/screenshots/shows.jpg) | ![Weekly calendar of aired and upcoming episodes](.github/screenshots/calendar.jpg) |
| **Downloads** | **Interactive search** |
| ![Downloads page with a season pack and two episodes in progress](.github/screenshots/downloads.jpg) | ![Interactive search results with scores and season packs](.github/screenshots/interactive-search.jpg) |

**On the phone**

<p>
  <img src=".github/screenshots/mobile-today.jpg" alt="Today page on a phone" width="30%">
  <img src=".github/screenshots/mobile-calendar.jpg" alt="Calendar on a phone" width="30%">
  <img src=".github/screenshots/mobile-downloads.jpg" alt="Downloads page on a phone" width="30%">
</p>

<sub>Screenshots use a demo library with sample releases. Show artwork comes from TVMaze and belongs to its owners.</sub>

---

## 🧠 Key Features

### 🔍 Search & Filtering

- 📺 Track TV shows with metadata from TVMaze (automatic background sync every 6h that removes episodes TVMaze no longer lists)
- 🔍 Search for episodes via Prowlarr indexers with standard and season-less release matching
- 🎛️ Keyword-based **filter engine**: profiles with `required` / `rejected` / `preferred` (scored) patterns, per-show search patterns and global defaults
- 🏷️ Custom aliases per show, searched alongside the canonical name
- 🌸 **Anime support & auto-detection**: Automatic anime classification from genres, dedicated anime search patterns, absolute episode numbering (`- 12`, `Ep 12`, `[12]`), ordinal seasons (`2nd Season`), `Part` / `Cour` parsing, and CRC32 hash stripping
- 🗺️ **Season mappings**: Map TVMaze seasons/episode ranges to how releases are actually named (different season, part, or episode offset). Used in search, RSS, and import
- 📦 **Season packs & batches**: Detects batch releases, including packs with several seasons. You choose which seasons to add, and Gorgon imports the matching episodes when the torrent completes
- ⬆️ **Upgrades**: Automatic score-based upgrades, and manual searches on downloaded episodes count as upgrades. A release you pick yourself (interactive search, magnet or manual import) is never replaced automatically. The previous release is restored if an upgrade is cancelled, stalls, or gets blacklisted
- 🚫 **Blacklist**: Stalled releases are blacklisted automatically. Entries can be reviewed and removed in Settings or on the show page

### 💾 Downloads & Library

- 💾 Automate downloads with qBittorrent integration, including live speed monitoring and direct pause/resume torrent controls
- 🧲 **Magnet links**: Paste a magnet link on the show page and Gorgon detects whether it is a single episode or a batch
- 🧹 Organize downloads into the library using **hardlinks or symlinks**, with a configurable episode naming template and live preview
- 📂 **Library scan**: Match existing media files on disk to a show's episodes (when adding a show or from its page)
- 👻 **Orphaned torrents**: See torrents in the Gorgon category that aren't linked to any episode, import them manually, or clean them up (manually or automatically)
- 🌱 **Seed cleanup**: Optionally remove imported torrents once they reach a seed ratio or seed time limit

### 🛡️ Operations & Security

- 🔐 **Optional authentication**: Login-protected Web UI and API key access for the REST API
- 💽 **Backup & restore**: Consistent SQLite backups on demand or on a schedule, with retention
- 🩺 **Health page**: System checks (Prowlarr, qBittorrent, Telegram, disk space, background workers), issues on hover of the sidebar status, and on-demand background worker runs
- 📜 **Activity history**: Snatches, imports, upgrades, blacklists, failures and deletions with filtering, plus a per-episode search timeline
- 📝 **Logs page**: Live log stream with search and filters by level, component and time. Each show page links to its own logs, and logs can be exported for bug reports with credentials removed
- 🧠 Background scheduler with graceful shutdown, periodic sync, cleanup, backup and update routines
- ✈️ **Telegram bot**: Remote control without port forwarding (`/downloads`, `/shows`, `/wanted`, `/add`, `/history`, `/summary`) with a persistent 2x2 quick keyboard, slash-command autocomplete, release upgrade alerts (`Old → New` score & cutoff progress), and blacklist notifications

### 💻 Interface

- 🏠 **Today** home screen with a guided setup checklist
- ⌨️ **Command palette** (`Ctrl+K`) with one-step quick add of new shows
- 📅 Calendar page with upcoming releases, a "now" marker, and collapsed empty days
- 📥 Downloads page with active progress, live transfer speeds, category filtering, grouped batch torrents, and torrent state controls
- 🕒 **Timezone awareness**: Configurable application timezone used for the calendar, air times, and daily summaries
- ⚡ Live UI updates via WebSocket and Idiomorph DOM morphing (episode tracking buttons update in real time)
- 💻 Responsive Web UI built with HTML + HTMX (mobile navigation drawer, fonts and front-end libraries served by Gorgon itself, no CDN needed)
- 📖 Open API docs served at `/api/v1/docs` (Swagger)

---

## 📦 Stack

- **Backend**: Go 1.26+ (single binary, no runtime dependencies)
- **Frontend**: HTML + HTMX (server-rendered with progressive enhancement)
- **Database**: SQLite (lightweight and embedded)
- **Torrent Client**: [qBittorrent](https://www.qbittorrent.org/)
- **Indexer Integration**: [Prowlarr](https://github.com/Prowlarr/Prowlarr)
- **Scheduler/Jobs**: Custom cron-based workers
- **Notifications**: Telegram Bot API

> ❗ Note: Gorgon does not provide or host any content. You must configure your own torrent client and indexer.

---

## ⚙️ Requirements

- Go 1.26+ (only to build from source)
- [qBittorrent](https://www.qbittorrent.org/) (with Web UI enabled)
- [Prowlarr](https://github.com/Prowlarr/Prowlarr) (torrent/usenet indexer aggregator)
- ~50MB disk space (SQLite database + logs, plus backups if enabled)

---

## 🐳 Docker & Docker Compose

You can run Gorgon and its dependencies (Prowlarr, qBittorrent) using Docker Compose for a quick and easy setup.

1.  **Create a `docker-compose.yml` file:**

    ```yaml
    services:
      gorgon:
        container_name: gorgon
        image: ghcr.io/jusoaresg/gorgon:latest
        ports:
          - "8080:8080"
        volumes:
          - path/to/gorgon/configs:/configs
          - path/to/your/downloads:/downloads   # must be the same folder qBittorrent downloads to
          - path/to/your/shows:/shows
        networks:
          - gorgon-network

      prowlarr:
          container_name: prowlarr
          image: ghcr.io/hotio/prowlarr
          ports:
            - "9696:9696"
          environment:
            - PUID=1000
            - PGID=1000
            - UMASK=002
            - TZ=America/Sao_Paulo
          volumes:
            - path/to/your/prowlarr/config:/config
          restart: unless-stopped
          networks:
              - gorgon-network

      qbittorrent:
        container_name: qbittorrent
        image: lscr.io/linuxserver/qbittorrent:latest
        environment:
          - PUID=1000
          - PGID=1000
          - TZ=Etc/UTC
          - WEBUI_PORT=9191
          - TORRENTING_PORT=6881
        volumes:
          - path/to/your/downloads:/downloads   # same host folder as Gorgon's /downloads
          - path/to/your/torrent/config:/config
        ports:
          - 9191:9191
          - 6881:6881
          - 6881:6881/udp
        restart: unless-stopped
        networks:
            - gorgon-network

    networks:
      gorgon-network:
        driver: bridge
    ```

    > Gorgon and qBittorrent must see downloads at the **same path** (`/downloads` in both containers above), otherwise Gorgon can't find completed files to import.

2.  **Run it:**

    ```bash
    docker-compose up -d
    ```

This will pull the Gorgon image from GHCR along with its dependencies and start all services.

- **Gorgon** will be available at `http://localhost:8080`
- **Prowlarr** will be available at `http://localhost:9696`
- **qBittorrent** will be available at `http://localhost:9191`

### 🐳 Images

Pre-built images are published automatically to the [GitHub Container Registry](https://github.com/Jusoaresg/gorgon/pkgs/container/gorgon) when pushing to `main` or creating a release:

- `ghcr.io/jusoaresg/gorgon:latest`: built from `main`
- `ghcr.io/jusoaresg/gorgon:X.Y.Z` and `X.Y` are built from releases, for example `ghcr.io/jusoaresg/gorgon:0.3.0` and `0.3`.

Multi-architecture images are provided for `linux/amd64` and `linux/arm64`.

### 🌍 Environment Variables

| Variable | Description |
| --- | --- |
| `GORGON_PORT` | HTTP port (default `8080` in the Docker image, `8181` when running the binary) |
| `GORGON_DATA_DIR` | Single directory used for both config/database and base paths (takes precedence over `GORGON_BASE_DIR`) |
| `GORGON_BASE_DIR` | Base path containing the `configs`, `downloads` and `shows` folders |
| `GORGON_LOG_LEVEL` | Log level at startup: `ERROR`, `WARN`, `INFO` (default), `DEBUG` or `TRACE`. It can also be changed on the Logs page while Gorgon is running |
| `IN_DOCKER` | Set to `true` to use the container layout (`/configs`, `/downloads`, `/shows`). Already set in the official image |

---

## 🛠️ Running Without Docker

Pre-built binaries for Linux, Windows and macOS (`amd64` / `arm64`) are attached to each [GitHub Release](https://github.com/Jusoaresg/gorgon/releases).

To build from source (Go 1.26+):

```bash
git clone https://github.com/Jusoaresg/gorgon.git
cd gorgon
make build      # outputs ./tmp/main
./tmp/main
```

Other useful targets: `make run` (run with `go run`), `make test`, `make lint`, `make docs` (regenerate Swagger). By default, Gorgon runs at `http://localhost:8181` and stores its data under `./configs` in the working directory.

---

## 🔀 Using a Reverse Proxy

Gorgon blocks requests that come from other websites. For this to work behind a reverse proxy, the proxy must pass the original address and port. In nginx, use `proxy_set_header Host $http_host;`.

If the proxy changes the address or port, live updates stop. Without HTTPS, signing in and saving changes are blocked too. The same happens without HTTPS if the proxy sets `Referrer-Policy: no-referrer`.

---

## ⚙️ Initial Setup

The **Today** page shows a setup checklist with what is still missing. Settings live under **Settings**:

-   **Prowlarr** (**Settings → Prowlarr**):
    1.  Open Prowlarr at `http://localhost:9696`.
    2.  Go to **Settings > General** and copy your **API Key**.
    3.  Paste the API key in Gorgon to connect to Prowlarr.

-   **qBittorrent** (**Settings → qBittorrent**):
    1.  On the first run, qBittorrent will generate a random password. Check the logs for the `qbittorrent` container to find it: `docker-compose logs qbittorrent`.
    2.  The default username is `admin`.
    3.  Log in to the qBittorrent Web UI at `http://localhost:9191`.
    4.  Go to **Tools > Options > Web UI** and change the username and password.
    5.  Enter your new credentials in Gorgon.
    6.  Optionally enable **Orphaned Torrents Cleanup** and **Post-Import Seed Cleanup**.

-   **General** (**Settings → General**):
    1.  Set the shows library directory and the download staging folder.
    2.  Choose the **File Link Mode**:
        - `symlink` (default): works across different volumes/mounts.
        - `hardlink`: files survive torrent removal and don't depend on the download folder, but downloads and library **must be on the same filesystem and mount**. With separate Docker volumes for `/downloads` and `/shows`, hardlinks will fail.
    3.  Pick an **Episode Naming Template** (preset or custom, with live preview). Placeholders: `{show}`, `{season}`, `{season:02}`, `{season:03}`, `{episode}`, `{episode:02}`, `{episode:03}`, `{title}`. Default: `{show} - S{season}E{episode} - {title}`.
    4.  Select your local timezone so calendar airings and Telegram daily summaries align with your local time.

-   **Security** (**Settings → Security**), recommended if Gorgon is reachable from other machines:
    1.  Enable authentication and set a username and password for the Web UI.
    2.  Use the generated **API Key** to call the REST API (`X-Api-Key` header).
    3.  Keep **Allow public healthcheck endpoint** enabled if you rely on Docker `HEALTHCHECK` or uptime monitors.

-   **Backup** (**Settings → Backup**):
    - Create or restore SQLite backups on demand, or enable **Scheduled Backups** with an interval and retention. Backups are stored in `configs/backups`.
    - Show covers are kept in `configs/metadata` so they load even when TVMaze is offline. They are not part of the backup because Gorgon downloads them again when needed.

---

## 🎛️ Filtering

Gorgon filters search results and release candidates with **profiles**, **per-show search patterns**, and **episode number matching**.

### Filter Profiles

Profiles are reusable collections of **gates** and a search pattern, configured in **Settings → Filters** and shared across shows:

- `search`: the query template(s) used on Prowlarr
- `required`: words the release filename must contain
- `rejected`: words that disqualify a release
- `preferred`: words that add a configurable **score** weighing how strongly a release is wanted

A default profile can be set globally and applied to every show. Each profile can define its own search patterns, and the `preferred` patterns carry a score field.

### Defaults

Under **Settings → Filters**, global search behavior can be configured for every show:

- **Default filter profile**: applied to shows without their own profile (saves automatically when changed)
- **Use aliases when searching**: search releases using the show's aliases too
- **Ignore non-latin aliases**: skip aliases containing non-latin characters

### Per-show search patterns

Each show (via the **Edit Series** modal) can list its own **search patterns**, for when a specific show needs a particular query style. These are **combined** (and deduplicated) with the selected profile's search patterns, and each one becomes a Prowlarr query. The default `{alias} S{season:00}E{episode:00}` is **always searched first** (when not already listed) so the most precise episode query runs before the extra patterns.

### Placeholders

Patterns may use placeholders that are replaced with the show's data:

| Placeholder | Meaning |
| --- | --- |
| `{alias}` | Show name or alias used for the search |
| `{show}` | Canonical show name |
| `{season}` | Season number |
| `{season:00}` | Season number zero-padded |
| `{season:ord}` | Ordinal season number (`1st`, `2nd`, `3rd`...) |
| `{episode}` | Episode number |
| `{episode:00}` | Episode number zero-padded |
| `{part}` | Part/cour number (only when the episode has a part, e.g. via a season mapping) |
| `{part:00}` | Part/cour number zero-padded |
| `{part:ord}` | Ordinal part/cour number |

### 🌸 Anime & Season-less Releases

Gorgon automatically detects anime series when added (via TVMaze genre/type tags) and can be toggled manually per show (`standard` vs `anime`):

- **Auto-Prepended Patterns**: For anime shows, Gorgon automatically prepends `{alias} - {episode:00}` and `{alias} S{season:00} - {episode:00}` before general queries.
- **Flexible Token Matching**:
  - Standard notations: `S01E02`, `1x02`, `S01.E02`, `S01E02-E04`, standalone `E02`, `Episode 02`, `Ep. 02`, `Part 02`.
  - Anime notations: `Show - 12`, `Show - 05v2`, `Show Ep 12`, `Show [12]`.
  - Ordinal seasons and cours: `Show 2nd Season - 05`, `Show S2 Part 2 - 05`, `Show Part 2 - 05`.
- **CRC32 Checksum Stripping**: Automatically removes bracketed 8-character release hashes (e.g. `[26EF07AE]`) so checksum digits do not trigger false episode matches.
- **Season-less Fallback**: Releases without a season tag are treated as **Season 1**. When searching for Season 2+, season-less releases are rejected so they don't match the wrong season.

### 🗺️ Season Mappings

TVMaze numbering doesn't always match how releases are named (e.g. TVMaze lists one long season, while release groups split it into `Season 2` / `Part 2`, or restart episode numbers). In the **Edit Series** modal, the **Season Mappings** section maps a TVMaze season and episode range to:

- a **release season** and optional **release part/cour**
- a **release start episode** (to renumber episodes within the range)
- an optional **search pattern** used for that range

Mappings are used in manual and automatic search, the RSS worker, batch imports, library scans, manual imports, and magnet links.

### 📦 Batches & Season Packs

- Releases containing multiple episodes (season packs, `01-12` ranges, etc.) are detected and highlighted in interactive search, with a confirmation before downloading.
- **Several Seasons in One Download**: Packs such as `S01-S03`, `Seasons 1 to 3`, `S01+S02` or `Complete Series` are recognized. Interactive search shows which seasons the pack covers, and you choose which ones to add before downloading. The Add Magnet form has the same season choice.
- **Files Go to the Right Season**: The season comes from the file name (`S02E05`) or from its folder (`Season 2`, `S02`, `Season Two`). In a pack with several seasons, a file that does not say its season is left out instead of being guessed.
- Packs numbered from the first to the last episode with no season (for example `01-48` across several seasons) are not split into seasons yet.
- When a batch torrent completes, every matching episode is imported. Imports run incrementally and sequentially, with expandable progress in the UI.
- Batch torrents are grouped on the Downloads page.

---

## 🤖 Telegram Bot & Remote Control

Gorgon includes a Telegram bot that uses outbound long-polling, so you can receive notifications and control Gorgon from Telegram without opening router ports or configuring webhooks.

### 🔔 Event, Upgrade & Blacklist Notifications

- **Episode Snatched (`📥 Snatched`)**: Alerts when an episode release is grabbed and sent to qBittorrent, showing its quality score, indexer, a **🔗 View Release** link, and an expandable **⚙️ Options** menu to re-search or blacklist & re-search with 2-step confirmation.
- **Release Upgrades (`⬆️ Upgrade Snatched` / `⬆️ Upgraded`)**: Displays score progression (`Old Score → New Score`), filter profile cutoff status (`Score / Cutoff 🎯`), and the replaced release name.
- **Release Blacklisted (`🚫 Blacklisted`)**: Notifies whenever a release is blacklisted (automatically on `stalledDL`/`metaDL` timeouts or manually) with the exact reason and a **🔗 View Release** button while Gorgon searches for a replacement.
- **Episode Downloaded (`✅ Downloaded`)**: Confirms when downloads finish importing and linking into your library.
- **Short Headers**: Notifications start with the action and show name, so they read well in phone lock screen previews.

### 🎛️ Interactive Remote Control

- **Persistent 2x2 Quick Keyboard & Autocomplete**: Features a compact 2x2 reply keyboard (`📅 Today`, `📥 Downloads`, `📺 Shows`, `⏳ Wanted`) for one-tap access, alongside native `/` command autocomplete (`setMyCommands`).
- **Active Downloads (`/downloads` or `/dl`)**: Displays live download/upload speeds, progress percentage, downloaded vs. total file size (`MB`/`GB`), and a per-torrent control menu to pause, resume, remove, or blacklist & re-search in-place.
- **Library Browser (`/shows`)**: Paginated in-place series list where tapping any show opens its **Show Control Center** to search wanted episodes, sync metadata with TVMaze, or delete the series.
- **Wanted Queue (`/wanted`)**: Paginated list of aired missing/wanted episodes with an **Episode Control Center** to search right away, mark an episode as skipped, or jump to the show's control center.
- **TVMaze Search & Add (`/add`)**: Supports both direct queries (`/add Dandadan`) and an interactive conversational prompt when `/add` is selected from the menu, opening a paginated TVMaze browser and a **Show Add Control Center** (`Future`, `All`, or `None` monitoring).
- **Activity History (`/history`)**: Recent activity events, optionally filtered by type or limited in count (e.g. `/history failed`, `/history 10`).
- **Chat ID Authorization**: All bot commands and inline callbacks only respond to your configured `TelegramChatID`.

### 📅 Scheduled Daily Summary

- **Daily Overview**: Sends a daily summary of episodes scheduled to air each day at your configured local time (e.g., `08:00`), or on-demand via `/summary` (`📅 Today`).
- **Tree Layout**: Lists show titles, episode codes, local air times, and tracking statuses (`✅ Downloaded`, `📥 Snatched`, `⏳ Wanted`, `🔍 Missing`) as a tree.

---

## 📡 API

Gorgon exposes a REST API under `/api/v1`. Live Swagger documentation is available at:

- `/api/v1/docs`: interactive docs UI
- `/swagger.json`: OpenAPI 2.0 spec

The web UI consumes this same API, so every interaction in the interface maps to a documented endpoint.

When authentication is enabled, API requests must include the API key from **Settings → Security** in the `X-Api-Key` header.

---

## 🚧 Status

Latest release: **v0.3.0**. Gorgon is under active development, but usable for personal setups.

Current highlights: the filter engine (profiles, per-show patterns, scoring), anime auto-detection & absolute numbering, custom aliases, live UI updates via WebSocket, search → download → organize automation, and the Telegram bot.

Unreleased on `main` (available in the `latest` image): season packs & batch imports (including packs with several seasons), season mappings with Part/Cour support, magnet links, library scan, orphaned torrent management, seed cleanup, hardlink mode and naming templates, optional authentication, backup & restore, health checks, activity history, the new Logs page, the Today page, command palette, and a reworked visual identity.

---

## 🗺️ Roadmap

What's done and what's planned next.

### 🎯 Core Functionality
- **Search & Filtering:**
  - [X] Enable automatic and manual search triggers for individual episodes.
  - [X] Implement "Search All Missing" functionality on the show page.
  - [X] Implement the keyword-based scoring system for search results.
  - [X] Add filter profiles and per-show search patterns (combined and deduplicated).
  - [X] Support anime auto-detection, absolute numbering, and CRC checksum stripping.
  - [X] Support standalone episode matching with Season 1 fallback.
  - [X] Detect season packs and batch releases.
  - [X] Choose seasons when a pack covers more than one.
  - [X] Support per-show season mappings, ordinal seasons, and Part/Cour numbering.
  - [X] Manual upgrades with automatic restore of the previous release on failure.
  - [X] Blacklist management in the UI and API.
- **Organization & Tracking:**
  - [X] Add a "Downloads" page with live speed metrics, category filters, and pause/resume torrent controls.
  - [X] Add per-show custom aliases.
  - [X] Import batch torrents into multiple episodes.
  - [X] Add episodes from magnet links.
  - [X] Scan existing library folders and match files to episodes.
  - [X] Manage orphaned torrents (manual import and cleanup).
  - [X] Hardlink/symlink link modes with configurable naming templates.
  - [X] Activity history page and per-episode search timeline.
  - [ ] Add a "Bulk Edit" feature for managing multiple shows at once.
- **User Interface:**
  - [X] Create a "Calendar" page to display upcoming episode releases for tracked shows.
  - [X] Update episode buttons in real time via WebSocket.
  - [X] Configurable application timezone with localized calendar and release dates.
  - [X] Responsive mobile UI with drawer navigation and glassmorphic toast notifications.
  - [X] Today home screen with guided setup checklist.
  - [X] Command palette (`Ctrl+K`) with quick add.
- **System & Management:**
  - [X] Logs page with live stream, search, filters and export.
  - [X] Periodic TVMaze sync every 6 hours with cleanup of unsnatched removed episodes.
  - [X] Local copy of show covers, and automatic retries when TVMaze is offline.
  - [X] Remove season and show folders when their last episode is gone.
  - [X] Centralized scheduler manager with graceful shutdown and context cancellation.
  - [X] Optional Web UI authentication and API key.
  - [X] SQLite backup & restore with scheduled backups.
  - [X] Health page with system checks and on-demand worker runs.
  - [X] Post-import seed ratio/time cleanup.

### 🔌 Integrations
- **Notifications & Bots:**
  - [X] Telegram bot integration (snatch & download push alerts, scheduled daily summary, and interactive bot listener).
- **Torrent Clients:**
  - [ ] Add support for µTorrent.
  - [ ] Add support for Transmission.
  - [ ] Add support for Deluge.
- **Indexers:**
  - [ ] Add support for Jackett as an alternative to Prowlarr.
- **Automation:**
  - [X] Make the RSS feed worker honor filter profiles.

### 🧪 Development & DevOps
- **Testing:**
  - [X] Unit tests across the backend (services, repositories, filter engine, and race-tested scheduler).
- **Deployment:**
  - [X] Create a `Dockerfile` for the Gorgon application.
  - [X] Set up a `docker-compose.yml` file for a complete, one-command deployment with Prowlarr and a torrent client.
  - [X] Implement a CI pipeline for automated testing and builds.
  - [X] Automatically publish Docker images to GHCR on `main` and releases (multi-arch).
  - [X] Automate GitHub Releases with binaries via GoReleaser.
  - [X] Dependabot for Go and GitHub Actions dependency updates.
  - [X] Security scanning with CodeQL and `govulncheck`.

## ☕ Support

Gorgon is free and open source, built and maintained in my spare time. If it saves you some work, you can support its development on Ko-fi.

[![Support me on Ko-fi](https://img.shields.io/badge/Ko--fi-Support%20Gorgon-FF5E5B?logo=ko-fi&logoColor=white)](https://ko-fi.com/jusoares)

Starring the repo, reporting bugs and sharing Gorgon with other self-hosters helps a lot too.

---

## 📜 Disclaimer

> Gorgon is a personal open-source project for media organization and automation.  
> It **does not host, provide, or encourage access to copyrighted content**.  
> The user is solely responsible for how they configure and use the software.

---

## 🧑‍💻 Author

**Juliano Soares San Gregorio**  
[GitHub](https://github.com/jusoaresg) · [LinkedIn](https://linkedin.com/in/juliano-gregorio) · [Ko-fi](https://ko-fi.com/jusoares)

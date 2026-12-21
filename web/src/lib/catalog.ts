import type { App } from '../api/docker'
import { newPassword } from '../api/sharing'
import type { Container } from '../api/types'
import { t } from './i18n'

/** lib marks a folder of the user's files in a storage pool; the rest is the app's own data */
type Mount = { target: string; label: string; dir: string; lib?: boolean }
export type CatalogApp = {
  id: string
  name: string
  icon: string
  image: string
  tag: string
  category: string
  dev: string
  desc: string
  about: string
  port: number
  containerPort?: number
  /** When the web page isn't at the root path */
  path?: string
  mounts: Mount[]
  env?: { key: string; value: string; label: string }[]
  /** Listed under Featured */
  featured?: boolean
  /** Ports to open besides the main one */
  ports?: string[]
  /** The web page only accepts requests on the port it is reached at: use the same port inside the container and put it in this variable */
  portEnv?: string
  user?: string
  /** Shared memory, MB */
  shm?: number
  cmd?: string[]
  /** What to know before and after installing */
  note?: string
  /** Works best on the host network, for this reason; offered as a switch when installing, on by default */
  host?: string
  /** Compose only: more fields of the main service, indented from the service's properties */
  extra?: string
  /** Companion services; only apps with these use Compose. dir is the project folder, secret is a random password */
  more?: (dir: string, secret: string) => string
}

const CONFIG: Mount = { target: '/config', label: t`Config and data`, dir: 'config' }
const data = (target: string, label = t`Data`): Mount => ({ target, label, dir: 'data' })
/** dir is named in English in every language, like every folder YesNAS makes */
const lib = (target: string, label: string, dir: string): Mount => ({ target, label, dir, lib: true })
const USER = '1000:1000'
const SOCK: Mount = { target: '/var/run/docker.sock', label: t`Docker socket`, dir: '/var/run/docker.sock' }
const ROOT_NOTE = t`It has full control of Docker, which means root access to the server.`
const ids = (user = 'PUID', group = 'PGID') => [{ key: user, value: '1000', label: t`Run as user` }, { key: group, value: '1000', label: t`Run as group` }]

const LSIO = 'LinuxServer.io'
/** jlesage images show a desktop program in a web page */
const GUI = [{ key: 'ENABLE_CJK_FONT', value: '1', label: t`Show CJK text` }, { key: 'DARK_MODE', value: '1', label: t`Dark interface` }]
const OPEN = t`No password by default. Anyone on your local network can open it.`

export const CATEGORIES = [t`Media`, t`Photos`, t`Reading`, t`Downloads`, t`Files`, t`Productivity`, t`Lifestyle`, t`Smart home`, t`Networking`, t`Security`, t`Utilities`, t`Developer`, 'AI', t`Games`]

/** App Center */
export const CATALOG: CatalogApp[] = [
  { id: 'jellyfin', name: 'Jellyfin', icon: 'jellyfin', image: 'jellyfin/jellyfin', tag: '10', category: t`Media`, dev: 'Jellyfin Project', desc: t`Open-source media system, no subscriptions, no tracking`, about: t`Turns movies, shows and music into a beautiful poster wall and streams to TVs, phones and browsers. Supports subtitles and multiple users.`, port: 8096, mounts: [lib('/media', t`Media library`, 'Movies'), CONFIG, { target: '/cache', label: t`Cache`, dir: 'cache' }], user: USER, featured: true },
  {
    id: 'immich', name: 'Immich', icon: 'immich', image: 'ghcr.io/immich-app/immich-server', tag: 'release', category: t`Photos`, dev: 'Immich', desc: t`Fast self-hosted photo library with phone backup`, about: t`Automatic phone backup, face recognition, maps, memories and full-text search, close to a commercial photo app.`, port: 2283, mounts: [lib('/data', t`Photos folder`, 'Photos')], featured: true,
    note: t`Also installs a database, cache and recognition service. Downloads about 3 GB and uses over 2 GB of memory.`,
    env: [{ key: 'DB_PASSWORD', value: '', label: t`Database password` }],
    extra: 'depends_on:\n  - redis\n  - database',
    more: (dir, secret) => `
  immich-machine-learning:
    image: ghcr.io/immich-app/immich-machine-learning:release
    volumes:
      - model-cache:/cache
    restart: unless-stopped

  redis:
    image: valkey/valkey:8-alpine
    restart: unless-stopped

  database:
    image: ghcr.io/immich-app/postgres:14-vectorchord0.4.3-pgvectors0.2.0
    environment:
      POSTGRES_PASSWORD: "${secret}"
      POSTGRES_USER: postgres
      POSTGRES_DB: immich
      POSTGRES_INITDB_ARGS: "--data-checksums"
    volumes:
      - ${JSON.stringify(`${dir}/postgres:/var/lib/postgresql/data`)}
    shm_size: 128mb
    restart: unless-stopped

volumes:
  model-cache:
`,
  },
  { id: 'homeassistant', name: 'Home Assistant', icon: 'home-assistant', image: 'homeassistant/home-assistant', tag: 'stable', category: t`Smart home`, dev: 'Open Home Foundation', desc: t`Open-source smart home hub, local first`, about: t`Connects lights, sensors and air conditioners from different brands and lets automations run your home. All data stays local.`, port: 8123, mounts: [CONFIG], featured: true, host: t`Finds devices on your local network` },
  { id: 'vaultwarden', name: 'Vaultwarden', icon: 'vaultwarden-light', image: 'vaultwarden/server', tag: 'latest', category: t`Security`, dev: 'dani-garcia', desc: t`Lightweight Bitwarden-compatible password manager`, about: t`Syncs passwords, passkeys and secure notes with the official Bitwarden apps, using very few resources.`, port: 8222, containerPort: 80, mounts: [data('/data', t`Vault`)], featured: true, env: [{ key: 'SIGNUPS_ALLOWED', value: 'true', label: t`Allow sign-ups` }], note: t`Browsers require HTTPS to sign in, so set up a reverse proxy first. After creating your account, set "Allow sign-ups" to false.` },
  { id: 'plex', name: 'Plex', icon: 'plex-light', image: 'plexinc/pms-docker', tag: 'latest', category: t`Media`, dev: 'Plex Inc.', desc: t`Personal media server, streams across devices`, about: t`Powerful media management and remote streaming, with apps for almost every device. Some advanced features need Plex Pass.`, port: 32400, path: '/web', mounts: [lib('/data', t`Media library`, 'Movies'), CONFIG], env: [{ key: 'PLEX_CLAIM', value: '', label: t`Claim code` }, { key: 'PLEX_UID', value: '1000', label: t`Run as user` }, { key: 'PLEX_GID', value: '1000', label: t`Run as group` }], note: t`Get a claim code at plex.tv/claim. It's valid for 4 minutes. Without it, you'll need to finish setup on the server itself.` },
  { id: 'navidrome', name: 'Navidrome', icon: 'navidrome-light', image: 'deluan/navidrome', tag: 'latest', category: t`Media`, dev: 'Deluan Quintão', desc: t`Music streaming server, Subsonic-compatible`, about: t`A modern music server built for large local libraries, compatible with dozens of Subsonic apps.`, port: 4533, mounts: [lib('/music', t`Music folder`, 'Music'), data('/data')], user: USER },
  { id: 'syncthing', name: 'Syncthing', icon: 'syncthing', image: 'syncthing/syncthing', tag: 'latest', category: t`Files`, dev: 'Syncthing Foundation', desc: t`Continuous peer-to-peer encrypted file sync`, about: t`Syncs folders between computers, phones and the NAS in real time, without any cloud server.`, port: 8384, mounts: [lib('/var/syncthing', t`Sync folder`, 'Sync')], ports: ['22000:22000/tcp', '22000:22000/udp', '21027:21027/udp'], env: [{ key: 'PUID', value: '1000', label: t`Run as user` }, { key: 'PGID', value: '1000', label: t`Run as group` }], note: t`After opening it, add an admin password in settings first.` },
  {
    id: 'paperless', name: 'Paperless-ngx', icon: 'paperless-ngx', image: 'paperlessngx/paperless-ngx', tag: 'latest', category: t`Files`, dev: 'Paperless-ngx', desc: t`Scan archiving and full-text search`, about: t`Recognizes text in scans, tags and files them, and turns paper documents into a searchable archive.`, port: 8010, containerPort: 8000, mounts: [lib('/usr/src/paperless/media', t`Document library`, 'Documents'), data('/usr/src/paperless/data'), { target: '/usr/src/paperless/consume', label: t`Inbox`, dir: 'consume' }],
    env: [{ key: 'PAPERLESS_REDIS', value: 'redis://redis:6379', label: t`Cache URL` }, { key: 'PAPERLESS_OCR_LANGUAGES', value: 'chi-sim', label: t`Install OCR languages` }, { key: 'PAPERLESS_OCR_LANGUAGE', value: 'chi_sim+eng', label: t`OCR languages` }, { key: 'USERMAP_UID', value: '1000', label: t`Run as user` }, { key: 'USERMAP_GID', value: '1000', label: t`Run as group` }],
    extra: 'depends_on:\n  - redis',
    more: () => `
  redis:
    image: valkey/valkey:8-alpine
    restart: unless-stopped
`,
  },
  { id: 'openlist', name: 'OpenList', icon: 'openlist', image: 'openlistteam/openlist', tag: 'latest', category: t`Files`, dev: 'OpenList', desc: t`Unified cloud drives and WebDAV`, about: t`Mounts local folders and cloud drives in one list, with online preview and WebDAV. Community continuation of AList.`, port: 5244, mounts: [data('/opt/openlist/data')], user: USER, note: t`The initial admin password is in the container logs.` },
  { id: 'photoprism', name: 'PhotoPrism', icon: 'photoprism-light', image: 'photoprism/photoprism', tag: 'latest', category: t`Photos`, dev: 'PhotoPrism UG', desc: t`AI-powered photo management`, about: t`Uses machine learning to classify photos and recognize places and people. Great for organizing years of photos.`, port: 2342, mounts: [lib('/photoprism/originals', t`Photos folder`, 'Photos'), { target: '/photoprism/storage', label: t`Index`, dir: 'storage' }], featured: true, env: [{ key: 'PHOTOPRISM_ADMIN_PASSWORD', value: '', label: t`Password for admin` }, { key: 'PHOTOPRISM_UID', value: '1000', label: t`Run as user` }, { key: 'PHOTOPRISM_GID', value: '1000', label: t`Run as group` }] },
  { id: 'gitea', name: 'Gitea', icon: 'gitea', image: 'gitea/gitea', tag: 'latest', category: t`Developer`, dev: 'Gitea', desc: t`Lightweight self-hosted Git service`, about: t`Repositories, issues, pull requests and CI, all in a single binary.`, port: 3001, containerPort: 3000, mounts: [data('/data', t`Repository data`)], env: [{ key: 'USER_UID', value: '1000', label: t`Run as user` }, { key: 'USER_GID', value: '1000', label: t`Run as group` }] },
  { id: 'portainer', name: 'Portainer', icon: 'portainer', image: 'portainer/portainer-ce', tag: 'lts', category: t`Developer`, dev: 'Portainer.io', desc: t`Visual container management`, about: t`Manage containers, images, networks and volumes on multiple hosts from your browser.`, port: 9000, mounts: [data('/data'), SOCK], note: t`${ROOT_NOTE} Open it and set a password within a few minutes of installing, or you'll need to restart the container.` },
  { id: 'grafana', name: 'Grafana', icon: 'grafana', image: 'grafana/grafana', tag: 'latest', category: t`Utilities`, dev: 'Grafana Labs', desc: t`Metrics dashboards and alerts`, about: t`Connects to Prometheus, InfluxDB and more, and turns system metrics into beautiful dashboards.`, port: 3003, containerPort: 3000, mounts: [data('/var/lib/grafana')], user: '1000:0', note: t`The initial username and password are both admin. You'll be asked to change it after signing in.` },
  { id: 'uptime', name: 'Uptime Kuma', icon: 'uptime-kuma', image: 'louislam/uptime-kuma', tag: '2', category: t`Utilities`, dev: 'Louis Lam', desc: t`Uptime monitoring and alerts`, about: t`Monitors websites, ports and containers, and notifies you via Telegram, email and more when something goes down.`, port: 3002, containerPort: 3001, mounts: [data('/app/data')], featured: true },
  { id: 'memos', name: 'Memos', icon: 'memos', image: 'neosmemo/memos', tag: 'stable', category: t`Productivity`, dev: 'usememos', desc: t`Lightweight notes and quick thoughts`, about: t`Jot down ideas like posting a tweet, with Markdown, tags and full-text search.`, port: 5230, mounts: [data('/var/opt/memos')], featured: true, user: USER },
  { id: 'npm', name: 'Nginx Proxy Manager', icon: 'nginx-proxy-manager', image: 'jc21/nginx-proxy-manager', tag: '2', category: t`Networking`, dev: 'jc21', desc: t`Reverse proxy with free HTTPS certificates`, about: t`Set up domain forwarding visually and get Let's Encrypt certificates in one click.`, port: 81, mounts: [data('/data'), { target: '/etc/letsencrypt', label: t`Certificates`, dir: 'letsencrypt' }], ports: ['8880:80', '4443:443'], note: t`Web traffic uses ports 8880 (HTTP) and 4443 (HTTPS). Forward 80 and 443 to them on your router.` },
  { id: 'frigate', name: 'Frigate', icon: 'frigate-light', image: 'ghcr.io/blakeblackshear/frigate', tag: 'stable', category: t`Smart home`, dev: 'Blake Blackshear', desc: t`Local AI camera recording and detection`, about: t`Connects to RTSP cameras, detects people, cars and pets in real time, and records events locally.`, port: 5000, mounts: [lib('/media/frigate', t`Recordings folder`, 'Recordings'), CONFIG], shm: 256, note: t`Port 5000 needs no sign-in, so anyone on your local network can see the video. After installing, add cameras in the web config editor.` },
  { id: 'emby', name: 'Emby', icon: 'emby', image: 'emby/embyserver', tag: 'latest', category: t`Media`, dev: 'Emby LLC', desc: t`Mature home media server`, about: t`Organizes movies, shows and music for playback on TVs, phones and browsers. Some advanced features need Emby Premiere.`, port: 8097, containerPort: 8096, mounts: [lib('/mnt/media', t`Media library`, 'Movies'), CONFIG], env: ids('UID', 'GID') },
  { id: 'seerr', name: 'Seerr', icon: 'jellyseerr', image: 'ghcr.io/seerr-team/seerr', tag: 'latest', category: t`Media`, dev: 'Seerr', desc: t`Request page for family movie picks`, about: t`Family members search for what they want to watch and submit it. Once you approve, it goes to Sonarr and Radarr. Supports Jellyfin, Emby and Plex.`, port: 5055, mounts: [{ target: '/app/config', label: t`Config and data`, dir: 'config' }] },
  { id: 'audiobookshelf', name: 'Audiobookshelf', icon: 'audiobookshelf', image: 'ghcr.io/advplyr/audiobookshelf', tag: 'latest', category: t`Reading`, dev: 'advplyr', desc: t`Audiobook and podcast server`, about: t`Manages audiobooks and podcasts, remembers where you left off, and has companion phone apps.`, port: 13378, containerPort: 80, mounts: [lib('/audiobooks', t`Audiobooks folder`, 'Audiobooks'), CONFIG, { target: '/metadata', label: t`Covers and cache`, dir: 'metadata' }] },
  { id: 'kavita', name: 'Kavita', icon: 'kavita', image: 'jvmilazz0/kavita', tag: 'latest', category: t`Reading`, dev: 'Kavita', desc: t`Read comics and ebooks online`, about: t`A fast, beautiful reading server for EPUB, PDF and comic archives that tracks your reading progress.`, port: 5001, containerPort: 5000, mounts: [lib('/books', t`Books folder`, 'Books'), { target: '/kavita/config', label: t`Config and data`, dir: 'config' }], featured: true },
  { id: 'komga', name: 'Komga', icon: 'komga', image: 'gotson/komga', tag: 'latest', category: t`Reading`, dev: 'gotson', desc: t`Comic library`, about: t`Organizes comics by series. Read in the browser or with any OPDS reader.`, port: 25600, mounts: [lib('/data', t`Comics folder`, 'Comics'), CONFIG], user: USER },
  { id: 'calibre-web', name: 'Calibre-Web', icon: 'calibre-web', image: 'linuxserver/calibre-web', tag: 'latest', category: t`Reading`, dev: 'LinuxServer.io', desc: t`Calibre library on the web`, about: t`Browse, read and download ebooks from your Calibre library in the browser, and send them to Kindle.`, port: 8083, mounts: [lib('/books', t`Library folder`, 'Library'), CONFIG], env: ids(), note: t`The library folder must contain a metadata.db created by Calibre. Initial username admin, password admin123.` },
  { id: 'freshrss', name: 'FreshRSS', icon: 'freshrss', image: 'freshrss/freshrss', tag: 'latest', category: t`Reading`, dev: 'FreshRSS', desc: t`Your own RSS reader`, about: t`A lightweight multi-user feed aggregator that works with many mobile reader apps.`, port: 8084, containerPort: 80, mounts: [data('/var/www/FreshRSS/data'), { target: '/var/www/FreshRSS/extensions', label: t`Extensions`, dir: 'extensions' }] },
  { id: 'qbittorrent', name: 'qBittorrent', icon: 'qbittorrent', image: 'linuxserver/qbittorrent', tag: 'latest', category: t`Downloads`, dev: 'LinuxServer.io', desc: t`BitTorrent downloads, managed on the web`, about: t`A full-featured BitTorrent client with RSS, categories and speed limits.`, port: 8085, mounts: [lib('/downloads', t`Downloads folder`, 'Downloads'), CONFIG], ports: ['6882:6882/tcp', '6882:6882/udp'], portEnv: 'WEBUI_PORT', env: ids(), note: t`Username is admin. The temporary password is in the container logs.`, featured: true },
  { id: 'transmission', name: 'Transmission', icon: 'transmission', image: 'linuxserver/transmission', tag: 'latest', category: t`Downloads`, dev: 'LinuxServer.io', desc: t`Lightweight BitTorrent downloads`, about: t`A low-resource BitTorrent client with a simple interface, good for running all the time.`, port: 9091, mounts: [lib('/downloads', t`Downloads folder`, 'Downloads'), CONFIG], ports: ['51413:51413/tcp', '51413:51413/udp'], env: [{ key: 'USER', value: 'admin', label: t`Username` }, { key: 'PASS', value: '', label: t`Password` }, ...ids()] },
  { id: 'metube', name: 'MeTube', icon: 'metube', image: 'ghcr.io/alexta69/metube', tag: 'latest', category: t`Downloads`, dev: 'alexta69', desc: t`Paste a URL to download videos`, about: t`A web UI for yt-dlp. Paste a link to save video or audio to the NAS.`, port: 8086, containerPort: 8081, mounts: [lib('/downloads', t`Downloads folder`, 'Downloads')], env: ids() },
  { id: 'sonarr', name: 'Sonarr', icon: 'sonarr', image: 'linuxserver/sonarr', tag: 'latest', category: t`Downloads`, dev: 'LinuxServer.io', desc: t`Track and organize TV shows`, about: t`Tracks new episodes, sends them to your download client, then renames and files them.`, port: 8989, mounts: [lib('/media', t`Media library`, 'Movies'), lib('/downloads', t`Downloads folder`, 'Downloads'), CONFIG], env: ids() },
  { id: 'radarr', name: 'Radarr', icon: 'radarr', image: 'linuxserver/radarr', tag: 'latest', category: t`Downloads`, dev: 'LinuxServer.io', desc: t`Collect and organize movies`, about: t`Manages movies you want to watch, sends them to your download client, then renames and files them.`, port: 7878, mounts: [lib('/media', t`Media library`, 'Movies'), lib('/downloads', t`Downloads folder`, 'Downloads'), CONFIG], env: ids() },
  { id: 'prowlarr', name: 'Prowlarr', icon: 'prowlarr', image: 'linuxserver/prowlarr', tag: 'latest', category: t`Downloads`, dev: 'LinuxServer.io', desc: t`Manage indexers in one place`, about: t`Maintain your indexers in one place and sync them to Sonarr and Radarr automatically.`, port: 9696, mounts: [CONFIG], env: ids() },
  { id: 'pigallery2', name: 'PiGallery2', icon: '', image: 'bpatrik/pigallery2', tag: 'latest', category: t`Photos`, dev: 'bpatrik', desc: t`Fast folder-based photo gallery`, about: t`Reads your existing photo folders without changing the originals. Smooth even on low-end hardware.`, port: 8087, containerPort: 80, mounts: [lib('/app/data/images', t`Photos folder`, 'Photos'), { target: '/app/data/config', label: t`Config`, dir: 'config' }, { target: '/app/data/db', label: t`Index`, dir: 'db' }, { target: '/app/data/tmp', label: t`Thumbnails`, dir: 'tmp' }], env: [{ key: 'NODE_ENV', value: 'production', label: t`Run mode` }], note: t`The initial username and password are both admin. Change them after signing in.` },
  { id: 'photoview', name: 'Photoview', icon: 'photoview', image: 'photoview/photoview', tag: '2', category: t`Photos`, dev: 'Photoview', desc: t`A clean gallery for photographers`, about: t`Shows photos and RAW files by folder, with face recognition, maps and share links.`, port: 8089, containerPort: 80, mounts: [lib('/photos', t`Photos folder`, 'Photos'), { target: '/home/photoview/database', label: t`Database`, dir: 'database' }, { target: '/home/photoview/media-cache', label: t`Thumbnails`, dir: 'cache' }], env: [{ key: 'PHOTOVIEW_DATABASE_DRIVER', value: 'sqlite', label: t`Database type` }, { key: 'PHOTOVIEW_SQLITE_PATH', value: '/home/photoview/database/photoview.db', label: t`Database file` }, { key: 'PHOTOVIEW_LISTEN_IP', value: '0.0.0.0', label: t`Listen address` }], user: USER, note: t`On first open, set the photo path to /photos.` },
  { id: 'filebrowser', name: 'File Browser', icon: 'filebrowser', image: 'filebrowser/filebrowser', tag: 'latest', category: t`Files`, dev: 'File Browser', desc: t`Web file manager`, about: t`Upload, download, preview and share files in the browser, and give different people different folders.`, port: 8082, containerPort: 80, mounts: [lib('/srv', t`Files folder`, 'Files'), { target: '/database', label: t`Database`, dir: 'database' }, CONFIG], featured: true, user: USER, note: t`Username is admin. The initial password is in the container logs.` },
  { id: 'nextcloud', name: 'Nextcloud', icon: 'nextcloud', image: 'nextcloud', tag: 'latest', category: t`Files`, dev: 'Nextcloud GmbH', desc: t`Private cloud with calendar and contacts`, about: t`File sync, sharing, calendar, contacts and online collaboration, with apps for every platform.`, port: 8091, containerPort: 80, mounts: [data('/var/www/html', t`App and files`)], note: t`Uses SQLite by default, fine for one or two people. First start takes a minute or two.`, featured: true },
  { id: 'stirling-pdf', name: 'Stirling PDF', icon: 'stirling-pdf', image: 'stirlingtools/stirling-pdf', tag: 'latest', category: t`Files`, dev: 'Stirling Tools', desc: t`PDF toolbox`, about: t`Merge, split, compress, convert, watermark and OCR PDFs, processed only on your NAS.`, port: 8092, containerPort: 8080, mounts: [{ target: '/configs', label: t`Config`, dir: 'config' }], featured: true, note: t`First start takes about a minute. If asked to sign in, the initial username is admin and the password is stirling.` },
  { id: 'cloudreve', name: 'Cloudreve', icon: 'cloudreve', image: 'cloudreve/cloudreve', tag: 'latest', category: t`Files`, dev: 'Cloudreve', desc: t`Multi-user cloud drive with many storage backends`, about: t`A good-looking cloud drive that stores files locally or in object storage, with offline downloads and sharing.`, port: 5212, mounts: [data('/cloudreve/data', t`Data and files`)], note: t`The first user to sign up becomes the admin.` },
  { id: 'nodered', name: 'Node-RED', icon: 'node-red', image: 'nodered/node-red', tag: 'latest', category: t`Smart home`, dev: 'OpenJS Foundation', desc: t`Flow-based automation`, about: t`Wire devices, APIs and services together into automations, with almost no code.`, port: 1880, mounts: [data('/data')], note: t`No password by default. Anyone on your local network can change the flows.` },
  { id: 'esphome', name: 'ESPHome', icon: 'esphome-light', image: 'esphome/esphome', tag: 'stable', category: t`Smart home`, dev: 'Open Home Foundation', desc: t`DIY smart device firmware`, about: t`Build firmware for ESP32 and ESP8266 with simple config files and connect it straight to Home Assistant.`, port: 6052, mounts: [CONFIG], host: t`Finds devices on your local network` },
  { id: 'homebridge', name: 'Homebridge', icon: 'homebridge', image: 'homebridge/homebridge', tag: 'latest', category: t`Smart home`, dev: 'Homebridge', desc: t`Bring any device to Apple Home`, about: t`Uses plugins to add devices that don't support HomeKit to the Home app, so you can control them with Siri.`, port: 8581, mounts: [data('/homebridge')], host: t`Lets your iPhone find it` },
  { id: 'emqx', name: 'EMQX', icon: 'emqx', image: 'emqx/emqx', tag: '5', category: t`Smart home`, dev: 'EMQ', desc: t`MQTT message broker`, about: t`The hub that passes messages between smart devices, with a built-in web console.`, port: 18083, mounts: [data('/opt/emqx/data')], ports: ['1883:1883/tcp'], env: [{ key: 'EMQX_NODE__NAME', value: 'emqx@127.0.0.1', label: t`Node name` }], note: t`Console username admin, password public. Devices connect on port 1883, no password by default.` },
  { id: 'privatebin', name: 'PrivateBin', icon: 'privatebin', image: 'privatebin/nginx-fpm-alpine', tag: 'latest', category: t`Security`, dev: 'PrivateBin', desc: t`Encrypted self-destructing notes`, about: t`Content is encrypted in the browser before upload, so even the server can't read it. Set an expiration time.`, port: 8093, containerPort: 8080, mounts: [data('/srv/data')], user: USER, note: t`Browsers require HTTPS for encryption, so set up a reverse proxy first.` },
  { id: 'duplicati', name: 'Duplicati', icon: 'duplicati', image: 'linuxserver/duplicati', tag: 'latest', category: t`Security`, dev: 'LinuxServer.io', desc: t`Encrypted backup to cloud storage`, about: t`Encrypts and deduplicates files and backs them up to many cloud services on a schedule.`, port: 8200, mounts: [lib('/source', t`Folder to back up`, 'Documents'), lib('/backups', t`Local backup folder`, 'Backups'), CONFIG], env: [{ key: 'DUPLICATI__WEBSERVICE_PASSWORD', value: '', label: t`Password` }, { key: 'SETTINGS_ENCRYPTION_KEY', value: '', label: t`Config encryption key` }, ...ids()] },
  { id: 'backrest', name: 'Backrest', icon: '', image: 'garethgeorge/backrest', tag: 'latest', category: t`Security`, dev: 'garethgeorge', desc: t`Web UI for restic backups`, about: t`Scheduled incremental backups that keep multiple versions. Browse and restore single files anytime.`, port: 9898, mounts: [lib('/source', t`Folder to back up`, 'Documents'), data('/data'), CONFIG, { target: '/cache', label: t`Cache`, dir: 'cache' }], env: [{ key: 'BACKREST_DATA', value: '/data', label: t`Data location` }, { key: 'BACKREST_CONFIG', value: '/config/config.json', label: t`Config file` }, { key: 'XDG_CACHE_HOME', value: '/cache', label: t`Cache location` }] },
  { id: 'code-server', name: 'Code Server', icon: 'code-server.png', image: 'linuxserver/code-server', tag: 'latest', category: t`Developer`, dev: 'LinuxServer.io', desc: t`VS Code in the browser`, about: t`Write code from any device's browser while the environment and files stay on the NAS.`, port: 8444, containerPort: 8443, mounts: [lib('/config/workspace', t`Code folder`, 'Code'), CONFIG], featured: true, env: [{ key: 'PASSWORD', value: '', label: t`Password` }, ...ids()] },
  { id: 'forgejo', name: 'Forgejo', icon: 'forgejo', image: 'codeberg.org/forgejo/forgejo', tag: '15', category: t`Developer`, dev: 'Forgejo', desc: t`Community-run Git service`, about: t`A community fork of Gitea with repositories, issues, pull requests and automation.`, port: 3005, containerPort: 3000, mounts: [data('/data', t`Repository data`)], env: ids('USER_UID', 'USER_GID') },
  { id: 'n8n', name: 'n8n', icon: 'n8n', image: 'n8nio/n8n', tag: 'latest', category: t`Developer`, dev: 'n8n GmbH', desc: t`Visual workflow automation`, about: t`Connects hundreds of services into automations triggered on a schedule or by events, with AI support.`, port: 5678, mounts: [data('/home/node/.n8n')], env: [{ key: 'N8N_SECURE_COOKIE', value: 'false', label: t`HTTPS-only sign-in` }], featured: true },
  { id: 'jenkins', name: 'Jenkins', icon: 'jenkins', image: 'jenkins/jenkins', tag: 'lts', category: t`Developer`, dev: 'Jenkins', desc: t`Automated builds and deployment`, about: t`The veteran CI server with tons of plugins, for building, testing and releasing automatically.`, port: 8099, containerPort: 8080, mounts: [data('/var/jenkins_home')], note: t`The initial admin password is in the container logs.` },
  { id: 'arcane', name: 'Arcane', icon: 'arcane', image: 'ghcr.io/getarcaneapp/manager', tag: 'latest', category: t`Developer`, dev: 'Arcane', desc: t`Modern Docker management panel`, about: t`Manage containers, images, networks and Compose projects on the web.`, port: 3552, mounts: [data('/app/data'), SOCK], env: [{ key: 'ENCRYPTION_KEY', value: '', label: t`Encryption key` }], note: t`${ROOT_NOTE} Initial username arcane, password arcane-admin.` },
  { id: 'dozzle', name: 'Dozzle', icon: 'dozzle', image: 'amir20/dozzle', tag: 'latest', category: t`Developer`, dev: 'amir20', desc: t`Live container logs`, about: t`Search and follow logs from all containers on one page. Stores no data.`, port: 8095, containerPort: 8080, mounts: [SOCK], note: t`${ROOT_NOTE} No password by default. Anyone on your local network can see the logs.` },
  { id: 'adminer', name: 'Adminer', icon: 'adminer', image: 'adminer', tag: 'latest', category: t`Developer`, dev: 'Jakub Vrána', desc: t`Web database manager`, about: t`A small database tool for MySQL, PostgreSQL, SQLite and more.`, port: 8098, containerPort: 8080, mounts: [] },
  { id: 'it-tools', name: 'IT Tools', icon: 'it-tools-light', image: 'corentinth/it-tools', tag: 'latest', category: t`Developer`, dev: 'Corentin Thomasset', desc: t`Handy developer tools`, about: t`Hundreds of tools for encoding, hashing, timestamps, QR codes, regex and more, all running in the browser.`, port: 8094, containerPort: 80, mounts: [] },
  { id: 'excalidraw', name: 'Excalidraw', icon: 'excalidraw', image: 'excalidraw/excalidraw', tag: 'latest', category: t`Productivity`, dev: 'Excalidraw', desc: t`Hand-drawn style whiteboard`, about: t`Draw flowcharts, sketches and diagrams. Content stays in your browser and can be exported as images.`, port: 3006, containerPort: 80, mounts: [] },
  { id: 'homarr', name: 'Homarr', icon: 'homarr', image: 'ghcr.io/homarr-labs/homarr', tag: 'latest', category: t`Utilities`, dev: 'Homarr Labs', desc: t`Beautiful start page`, about: t`Puts your home services on one drag-and-drop page with downloads, calendar and system status.`, port: 7575, mounts: [data('/appdata')], env: [{ key: 'SECRET_ENCRYPTION_KEY', value: '', label: t`Encryption key` }] },
  { id: 'heimdall', name: 'Heimdall', icon: 'heimdall-light', image: 'linuxserver/heimdall', tag: 'latest', category: t`Utilities`, dev: 'LinuxServer.io', desc: t`Simple app launcher`, about: t`Turns your favorite links and services into a tidy page of icons.`, port: 8181, containerPort: 80, mounts: [CONFIG], env: ids() },
  { id: 'changedetection', name: 'changedetection.io', icon: 'changedetection', image: 'ghcr.io/dgtlmoon/changedetection.io', tag: 'latest', category: t`Utilities`, dev: 'dgtlmoon', desc: t`Get notified when a web page changes`, about: t`Watches prices, announcements and any web page, and alerts you by email and more when it changes.`, port: 5002, containerPort: 5000, mounts: [data('/datastore')] },
  { id: 'ntfy', name: 'ntfy', icon: 'ntfy', image: 'binwiederhier/ntfy', tag: 'latest', category: t`Utilities`, dev: 'Philipp C. Heckel', desc: t`Push notifications to your phone`, about: t`Push messages to phones and computers with a single simple request. Great for scripts and monitoring.`, port: 8182, containerPort: 80, mounts: [{ target: '/var/cache/ntfy', label: t`Message cache`, dir: 'cache' }, { target: '/etc/ntfy', label: t`Config`, dir: 'config' }], cmd: ['serve'] },
  { id: 'gotify', name: 'Gotify', icon: 'gotify', image: 'gotify/server', tag: 'latest', category: t`Utilities`, dev: 'Gotify', desc: t`Your own push notification service`, about: t`Receives messages from your services and pushes them to the web and Android phones.`, port: 8183, containerPort: 80, mounts: [data('/app/data')], env: [{ key: 'GOTIFY_DEFAULTUSER_PASS', value: '', label: t`Password for admin` }] },
  { id: 'actual', name: 'Actual Budget', icon: 'actual-budget', image: 'actualbudget/actual-server', tag: 'latest', category: t`Lifestyle`, dev: 'Actual', desc: t`Local-first budgeting`, about: t`Envelope budgeting with your data in your hands, synced across devices.`, port: 5006, mounts: [data('/data')], note: t`Browsers require HTTPS to use it, so set up a reverse proxy first.` },
  { id: 'mealie', name: 'Mealie', icon: 'mealie', image: 'ghcr.io/mealie-recipes/mealie', tag: 'latest', category: t`Lifestyle`, dev: 'Mealie', desc: t`Family recipes and shopping lists`, about: t`Paste a URL to save a recipe, plan weekly meals and generate shopping lists automatically.`, port: 9925, containerPort: 9000, mounts: [data('/app/data')], env: ids(), note: t`Initial username changeme@example.com, password MyPassword.` },
  { id: 'trilium', name: 'Trilium Notes', icon: 'trilium', image: 'triliumnext/trilium', tag: 'latest', category: t`Productivity`, dev: 'TriliumNext', desc: t`Tree-structured personal knowledge base`, about: t`A notes system built for the long haul, with rich text, code, relation maps and encrypted notes.`, port: 8184, containerPort: 8080, mounts: [data('/home/node/trilium-data')] },
  { id: 'beszel', name: 'Beszel', icon: 'beszel-light', image: 'henrygd/beszel', tag: 'latest', category: t`Utilities`, dev: 'henrygd', desc: t`Lightweight multi-server monitoring`, about: t`See resource history for multiple servers and containers, with alerts when thresholds are crossed.`, port: 8090, mounts: [data('/beszel_data')], note: t`After installing, follow the on-page steps to install a small agent on each machine you want to monitor.` },
  { id: 'openspeedtest', name: 'OpenSpeedTest', icon: 'openspeedtest', image: 'openspeedtest/latest', tag: 'latest', category: t`Networking`, dev: 'OpenSpeedTest', desc: t`Test local network speed`, about: t`Test the real speed to your NAS from any phone or computer browser, no app needed.`, port: 3007, containerPort: 3000, mounts: [] },
  { id: 'ddns-go', name: 'DDNS-GO', icon: '', image: 'jeessy/ddns-go', tag: 'latest', category: t`Networking`, dev: 'jeessy2', desc: t`Automatic DNS updates`, about: t`Updates DNS records at Alibaba Cloud, Tencent Cloud, Cloudflare and more when your public IP changes.`, port: 9876, mounts: [data('/root', t`Config`)], host: t`Reads IPv6 addresses from the network adapter` },
  { id: 'myspeed', name: 'MySpeed', icon: 'myspeed', image: 'germannewsmaker/myspeed', tag: 'latest', category: t`Networking`, dev: 'gnmyt', desc: t`Scheduled internet speed tests`, about: t`Runs speed tests on a schedule and charts download, upload and latency over time.`, port: 5216, mounts: [data('/myspeed/data')] },
  { id: 'librespeed', name: 'LibreSpeed', icon: 'librespeed-light', image: 'ghcr.io/librespeed/speedtest', tag: 'latest', category: t`Networking`, dev: 'LibreSpeed', desc: t`Open-source web speed test`, about: t`A lightweight speed test page for download, upload and latency to your NAS.`, port: 8185, containerPort: 8080, mounts: [] },
  { id: 'open-webui', name: 'Open WebUI', icon: 'open-webui-light', image: 'ghcr.io/open-webui/open-webui', tag: 'main', category: 'AI', dev: 'Open WebUI', desc: t`Your own AI chat interface`, about: t`Connects to Ollama or OpenAI-compatible APIs, with knowledge bases, web search and multiple users.`, port: 3008, containerPort: 8080, mounts: [data('/app/backend/data')], env: [{ key: 'OLLAMA_BASE_URL', value: '', label: t`Ollama URL` }], note: t`Downloads about 4 GB. First start takes a few minutes. Set the Ollama URL to http://<NAS IP>:11434.`, featured: true },
  { id: 'ollama', name: 'Ollama', icon: 'ollama', image: 'ollama/ollama', tag: 'latest', category: 'AI', dev: 'Ollama', desc: t`Run large language models locally`, about: t`Downloads and runs open-source LLMs and serves them to apps like Open WebUI.`, port: 11434, mounts: [data('/root/.ollama', t`Model@ai`)], note: t`Downloads about 3 GB. No web interface. Use it with Open WebUI. Without a GPU, only small models are practical.` },
  { id: 'lobe-chat', name: 'Lobe Chat', icon: 'lobe-chat', image: 'lobehub/lobe-chat', tag: 'latest', category: 'AI', dev: 'LobeHub', desc: t`Polished AI chat app`, about: t`Connects to many model providers, with plugins and an agent marketplace. Chat history stays in your browser.`, port: 3210, mounts: [], env: [{ key: 'ACCESS_CODE', value: '', label: t`Access password` }] },
  // —— Media ——
  { id: 'bazarr', name: 'Bazarr', icon: 'bazarr', image: 'linuxserver/bazarr', tag: 'latest', category: t`Media`, dev: LSIO, desc: t`Automatic subtitle downloads`, about: t`Works with Sonarr and Radarr to find the right subtitles for your movies and shows.`, port: 6767, mounts: [lib('/media', t`Media library`, 'Movies'), CONFIG], env: ids() },
  { id: 'tautulli', name: 'Tautulli', icon: 'tautulli', image: 'linuxserver/tautulli', tag: 'latest', category: t`Media`, dev: LSIO, desc: t`Plex viewing stats`, about: t`See who's watching what and for how long, and get notified when Plex has problems.`, port: 8186, containerPort: 8181, mounts: [CONFIG], env: ids() },
  { id: 'swingmusic', name: 'Swing Music', icon: 'swingmusic', image: 'ghcr.io/swingmx/swingmusic', tag: 'latest', category: t`Media`, dev: 'Swing Music', desc: t`Beautiful local music player`, about: t`Listen to your own music like a streaming service, with albums and artists organized and daily picks.`, port: 1970, mounts: [lib('/music', t`Music folder`, 'Music'), CONFIG], note: t`The initial username and password are both admin. Change them after signing in.` },
  { id: 'tvheadend', name: 'Tvheadend', icon: 'tvheadend.png', image: 'linuxserver/tvheadend', tag: 'latest', category: t`Media`, dev: LSIO, desc: t`Live TV and recording`, about: t`Connects IPTV or TV tuners so you can watch live TV and schedule recordings on your home devices.`, port: 9981, mounts: [lib('/recordings', t`Recordings folder`, 'TV recordings'), CONFIG], ports: ['9982:9982/tcp'], env: ids() },
  // online TV: live channels and IPTV playlists
  { id: 'iptvnator', name: 'IPTVnator', icon: 'iptvnator.png', image: '4gray/iptvnator', tag: 'latest', category: t`Media`, dev: '4gray', desc: t`Watch live TV in the browser`, about: t`Plays IPTV playlists (M3U, Xtream, Stalker) with channel groups, favorites and a program guide, on any device with a browser.`, port: 4333, containerPort: 80, mounts: [data('/data')], featured: true, note: OPEN },
  { id: 'dispatcharr', name: 'Dispatcharr', icon: '/api/v1/icon?image=ghcr.io/dispatcharr/dispatcharr', image: 'ghcr.io/dispatcharr/dispatcharr', tag: 'latest', category: t`Media`, dev: 'Dispatcharr', desc: t`Manage IPTV channels and program guides`, about: t`Combines IPTV sources into one tidy channel list with a program guide, and serves it to Jellyfin, Plex, Emby or any IPTV player.`, port: 9191, mounts: [data('/data')], note: t`Create the admin account on first visit, from your local network.` },
  { id: 'tunarr', name: 'Tunarr', icon: '/api/v1/icon?image=chrisbenincasa/tunarr', image: 'chrisbenincasa/tunarr', tag: 'latest', category: t`Media`, dev: 'Chris Benincasa', desc: t`Turn your library into live TV channels`, about: t`Builds round-the-clock TV channels from the movies and shows in Jellyfin, Plex or Emby, with a program guide, like cable TV.`, port: 8000, mounts: [{ target: '/config/tunarr', label: t`Config and data`, dir: 'config' }] },
  { id: 'ersatztv', name: 'ErsatzTV', icon: '/api/v1/icon?image=ghcr.io/ersatztv/ersatztv', image: 'ghcr.io/ersatztv/legacy', tag: 'latest', category: t`Media`, dev: 'ErsatzTV', desc: t`Your own TV channels with a guide`, about: t`Schedules your media into live channels with a program guide, watchable in Jellyfin, Plex or any IPTV player.`, port: 8409, mounts: [lib('/media', t`Media library`, 'Movies'), CONFIG] },
  // music
  {
    id: 'koel', name: 'Koel', icon: '/api/v1/icon?image=phanan/koel', image: 'phanan/koel', tag: 'latest', category: t`Media`, dev: 'Phan An', desc: t`Your own music streaming site`, about: t`A polished web music player for your own library, with playlists, lyrics, an equalizer and smart playlists.`, port: 8140, containerPort: 80, featured: true,
    mounts: [lib('/music', t`Music folder`, 'Music'), { target: '/var/www/html/storage/app/public/images', label: t`Album art`, dir: 'images' }, { target: '/var/www/html/storage/search-indexes', label: t`Search index`, dir: 'search' }],
    env: [{ key: 'DB_PASSWORD', value: '', label: t`Database password` }, { key: 'APP_KEY', value: '', label: t`Encryption key` }],
    note: t`Also installs a database. Sign in with admin@koel.dev and the password KoelIsCool, then change them.`,
    // the database sets itself up for about a minute the first time: wait until it answers, or the app gives up and restarts
    extra: 'depends_on:\n  database:\n    condition: service_healthy',
    more: (dir, secret) => `
  database:
    image: mariadb:11
    environment:
      MARIADB_ROOT_PASSWORD: "${secret}"
      MARIADB_DATABASE: koel
      MARIADB_USER: koel
      MARIADB_PASSWORD: "${secret}"
    volumes:
      - ${JSON.stringify(`${dir}/mysql:/var/lib/mysql`)}
    healthcheck:
      test: ["CMD", "healthcheck.sh", "--connect", "--innodb_initialized"]
      interval: 5s
      timeout: 5s
      retries: 60
      start_period: 30s
    restart: unless-stopped
`,
  },
  { id: 'feishin', name: 'Feishin', icon: '/api/v1/icon?image=ghcr.io/jeffvli/feishin', image: 'ghcr.io/jeffvli/feishin', tag: 'latest', category: t`Media`, dev: 'jeffvli', desc: t`Modern player for Navidrome and Jellyfin`, about: t`A good-looking web music player that connects to your Navidrome, Jellyfin or Subsonic server, with lyrics and smart queues.`, port: 9180, mounts: [], note: t`Sign in with your Navidrome, Jellyfin or Subsonic account.` },
  { id: 'music-assistant', name: 'Music Assistant', icon: '/api/v1/icon?image=ghcr.io/music-assistant/music-assistant', image: 'ghcr.io/music-assistant/server', tag: 'latest', category: t`Media`, dev: 'Open Home Foundation', desc: t`Play your music on every speaker`, about: t`Brings local music and streaming services together and plays them on Sonos, AirPlay, Chromecast and other speakers, in sync across rooms.`, port: 8141, containerPort: 8095, mounts: [lib('/media/music', t`Music folder`, 'Music'), data('/data')], ports: ['8097:8097/tcp'], host: t`Finds speakers on your local network` },
  { id: 'gonic', name: 'gonic', icon: '/api/v1/icon?image=sentriz/gonic', image: 'sentriz/gonic', tag: 'latest', category: t`Media`, dev: 'sentriz', desc: t`Very light Subsonic music server`, about: t`Serves your music folder to any Subsonic app on phones and computers, using very little memory.`, port: 4747, containerPort: 80, mounts: [lib('/music', t`Music folder`, 'Music'), data('/data'), { target: '/podcasts', label: t`Podcasts`, dir: 'podcasts' }, { target: '/playlists', label: t`Playlists`, dir: 'playlists' }, { target: '/cache', label: t`Cache`, dir: 'cache' }], note: t`The initial username and password are both admin. Change them after signing in.` },
  { id: 'music-tag', name: t`Music Tag`, icon: 'music-tag.png', image: 'xhongc/music_tag_web', tag: 'latest', category: t`Media`, dev: 'xhongc', desc: t`Fix music tags, covers and lyrics`, about: t`Edits song titles, artists, album art and lyrics in bulk, and looks them up online automatically.`, port: 8002, mounts: [lib('/app/media', t`Music folder`, 'Music'), data('/app/data')], env: [{ key: 'DJANGO_SECRET_KEY', value: '', label: t`Encryption key` }], note: t`The initial username and password are both admin. Change them after signing in.` },
  { id: 'owncast', name: 'Owncast', icon: 'owncast.png', image: 'owncast/owncast', tag: 'latest', category: t`Media`, dev: 'Owncast', desc: t`Your own live streaming room`, about: t`Go live by streaming from OBS. Viewers watch and chat in their browsers.`, port: 8102, containerPort: 8080, mounts: [data('/app/data')], ports: ['1935:1935/tcp'], note: t`The admin page is at /admin. Initial username admin, password abc123. Change it after signing in.` },
  { id: 'handbrake', name: 'HandBrake', icon: 'handbrake', image: 'jlesage/handbrake', tag: 'latest', category: t`Media`, dev: 'jlesage', desc: t`Video compression and transcoding`, about: t`Shrink and convert large videos from your browser. The NAS does the transcoding.`, port: 5801, containerPort: 5800, mounts: [lib('/storage', t`Videos folder`, 'Movies'), lib('/output', t`Output folder`, 'Transcoded'), CONFIG], env: GUI, note: OPEN },
  { id: 'mkvtoolnix', name: 'MKVToolNix', icon: 'mkvtoolnix.png', image: 'jlesage/mkvtoolnix', tag: 'latest', category: t`Media`, dev: 'jlesage', desc: t`Merge and split MKV videos`, about: t`Add or remove audio and subtitle tracks and join clips without re-encoding, in seconds.`, port: 5802, containerPort: 5800, mounts: [lib('/storage', t`Videos folder`, 'Movies'), CONFIG], env: GUI, note: OPEN },
  // —— Photos ——
  { id: 'photofield', name: 'Photofield', icon: '', image: 'ghcr.io/smilyorg/photofield', tag: 'latest', category: t`Photos`, dev: 'smilyorg', desc: t`Tens of thousands of photos on one screen`, about: t`Zoom through your whole photo library like a map, extremely fast, without changing the originals.`, port: 8103, containerPort: 8080, mounts: [lib('/app/photos', t`Photos folder`, 'Photos'), data('/app/data')], note: OPEN },
  { id: 'easyimage', name: 'EasyImage', icon: '', image: 'ddsderek/easyimage', tag: 'latest', category: t`Photos`, dev: 'icret', desc: t`Simple image hosting`, about: t`Upload images to get links, with compression, watermarks and batch upload. Great for blogging.`, port: 8104, containerPort: 80, mounts: [{ target: '/app/web/i', label: t`Images@photos`, dir: 'images' }, { target: '/app/web/config', label: t`Config`, dir: 'config' }], env: ids(), note: t`On first open, follow the on-page steps to set an admin password.` },
  // —— Reading ——
  { id: 'talebook', name: 'Talebook', icon: '', image: 'talebook/talebook', tag: 'latest', category: t`Reading`, dev: 'Talebook', desc: t`Personal library that handles Chinese well`, about: t`Upload ebooks to fill in covers and descriptions automatically, read online, or send to Kindle.`, port: 8105, containerPort: 80, mounts: [lib('/data', t`Library folder`, 'My library')], env: ids(), featured: true },
  { id: 'readeck', name: 'Readeck', icon: 'readeck', image: 'codeberg.org/readeck/readeck', tag: 'latest', category: t`Reading`, dev: 'Readeck', desc: t`Read later, with full-page saving`, about: t`Save articles, images and video links, read them without ads, and export them as ebooks.`, port: 8106, containerPort: 8000, mounts: [data('/readeck')] },
  { id: 'linkding', name: 'linkding', icon: 'linkding', image: 'sissbruecker/linkding', tag: 'latest', category: t`Reading`, dev: 'sissbruecker', desc: t`Simple bookmark manager`, about: t`Organize bookmarks with tags, fetch titles and descriptions automatically, with a browser extension.`, port: 9090, mounts: [data('/etc/linkding/data')], env: [{ key: 'LD_SUPERUSER_NAME', value: 'admin', label: t`Username` }, { key: 'LD_SUPERUSER_PASSWORD', value: '', label: t`Password` }] },
  { id: 'rsshub', name: 'RSSHub', icon: 'rsshub.png', image: 'diygod/rsshub', tag: 'latest', category: t`Reading`, dev: 'DIYgod', desc: t`RSS feeds for sites that don't have them`, about: t`Turns thousands of sites like Weibo, Bilibili and Zhihu into RSS. Pairs well with FreshRSS.`, port: 1200, mounts: [] },
  // —— Downloads ——
  { id: 'lidarr', name: 'Lidarr', icon: 'lidarr', image: 'linuxserver/lidarr', tag: 'latest', category: t`Downloads`, dev: LSIO, desc: t`Collect and organize music`, about: t`Tracks your favorite artists, sends releases to your download client, then renames and files them.`, port: 8686, mounts: [lib('/music', t`Music folder`, 'Music'), lib('/downloads', t`Downloads folder`, 'Downloads'), CONFIG], env: ids() },
  { id: 'jdownloader', name: 'JDownloader', icon: 'jdownloader2.png', image: 'jlesage/jdownloader-2', tag: 'latest', category: t`Downloads`, dev: 'jlesage', desc: t`Batch downloads from cloud drives and the web`, about: t`Paste links to detect files automatically, with multi-threaded, resumable downloads and auto-extract.`, port: 5803, containerPort: 5800, mounts: [lib('/output', t`Downloads folder`, 'Downloads'), CONFIG], env: GUI, note: OPEN },
  { id: 'pyload', name: 'pyLoad', icon: 'pyload', image: 'linuxserver/pyload-ng', tag: 'latest', category: t`Downloads`, dev: LSIO, desc: t`Lightweight web downloader`, about: t`Low resource use, good for running all the time to download files from the web and cloud drives.`, port: 8107, containerPort: 8000, mounts: [lib('/downloads', t`Downloads folder`, 'Downloads'), CONFIG], env: ids(), note: t`The initial username and password are both pyload. Change them after signing in.` },
  { id: 'deluge', name: 'Deluge', icon: 'deluge', image: 'linuxserver/deluge', tag: 'latest', category: t`Downloads`, dev: LSIO, desc: t`Plugin-rich BitTorrent downloads`, about: t`A lightweight BitTorrent client with plugins for auto-adding, categories and speed limits.`, port: 8112, mounts: [lib('/downloads', t`Downloads folder`, 'Downloads'), CONFIG], ports: ['58946:58946/tcp', '58946:58946/udp'], env: ids(), note: t`The initial password is deluge. Change it after signing in.` },
  { id: 'sabnzbd', name: 'SABnzbd', icon: 'sabnzbd-light', image: 'linuxserver/sabnzbd', tag: 'latest', category: t`Downloads`, dev: LSIO, desc: t`Usenet downloads`, about: t`Downloads, verifies, repairs and extracts automatically. Requires your own Usenet account.`, port: 8108, containerPort: 8080, mounts: [lib('/downloads', t`Downloads folder`, 'Downloads'), CONFIG], env: ids() },
  { id: 'jackett', name: 'Jackett', icon: 'jackett-light', image: 'linuxserver/jackett', tag: 'latest', category: t`Downloads`, dev: LSIO, desc: t`Unified indexer API`, about: t`Turns different indexers into one search API for your download tools.`, port: 9117, mounts: [CONFIG], env: ids() },
  { id: 'pinchflat', name: 'Pinchflat', icon: 'pinchflat.png', image: 'ghcr.io/kieraneglin/pinchflat', tag: 'latest', category: t`Downloads`, dev: 'kieraneglin', desc: t`Archive your favorite channels`, about: t`Subscribe to YouTube channels and playlists and save new videos to the NAS automatically.`, port: 8945, mounts: [lib('/downloads', t`Downloads folder`, 'Downloads'), CONFIG], note: OPEN },
  // —— Files ——
  { id: 'pairdrop', name: 'PairDrop', icon: 'pairdrop.png', image: 'linuxserver/pairdrop', tag: 'latest', category: t`Files`, dev: LSIO, desc: t`AirDrop on the web`, about: t`Open the same page on a phone and a computer to send files between them, no app needed.`, port: 3009, containerPort: 3000, mounts: [], env: ids(), featured: true },
  { id: 'convertx', name: 'ConvertX', icon: 'convertx.png', image: 'ghcr.io/c4illin/convertx', tag: 'latest', category: t`Files`, dev: 'C4illin', desc: t`Convert anything`, about: t`Images, video, audio, documents and ebooks, across over a thousand formats.`, port: 3010, containerPort: 3000, mounts: [data('/app/data')], env: [{ key: 'HTTP_ALLOWED', value: 'true', label: t`Allow HTTP access` }], note: t`Downloads about 1.5 GB. The first account to sign up becomes the admin.`, featured: true },
  { id: 'czkawka', name: 'Czkawka', icon: 'czkawka', image: 'jlesage/czkawka', tag: 'latest', category: t`Files`, dev: 'jlesage', desc: t`Clean up duplicate files and similar photos`, about: t`Finds duplicate files, similar images, empty folders and large files, and deletes only after you confirm.`, port: 5804, containerPort: 5800, mounts: [lib('/storage', t`Folder to clean up`, 'Files'), CONFIG], env: GUI, note: t`${OPEN} It can delete files in the selected folders, so check carefully before deleting.` },
  { id: 'gokapi', name: 'Gokapi', icon: '', image: 'f0rc3/gokapi', tag: 'latest', category: t`Files`, dev: 'Forceu', desc: t`Expiring file share links`, about: t`Upload files to get links that expire after a set time or number of downloads.`, port: 53842, path: '/admin', mounts: [data('/app/data', t`Files`), { target: '/app/config', label: t`Config`, dir: 'config' }], note: t`On first use, open /setup to finish setup.` },
  { id: 'sftpgo', name: 'SFTPGo', icon: 'sftpgo.png', image: 'drakkan/sftpgo', tag: 'latest', category: t`Files`, dev: 'SFTPGo', desc: t`SFTP and WebDAV file server`, about: t`Give different people different folders and quotas, with SFTP and web upload and download.`, port: 8109, containerPort: 8080, path: '/web/admin', mounts: [lib('/srv/sftpgo', t`Files folder`, 'Files'), { target: '/var/lib/sftpgo', label: t`Config and data`, dir: 'config' }], ports: ['2022:2022/tcp'], note: t`SFTP uses port 2022. Create the admin on first open.` },
  { id: 'resilio', name: 'Resilio Sync', icon: 'resiliosync', image: 'linuxserver/resilio-sync', tag: 'latest', category: t`Files`, dev: LSIO, desc: t`Peer-to-peer file sync`, about: t`Syncs directly between devices, good for large folders, with apps for phones and computers.`, port: 8888, mounts: [lib('/sync', t`Sync folder`, 'Sync'), CONFIG], ports: ['55555:55555/tcp'], env: ids() },
  // —— Productivity ——
  { id: 'siyuan', name: t`SiYuan`, icon: 'siyuan', image: 'b3log/siyuan', tag: 'latest', category: t`Productivity`, dev: 'B3log', desc: t`Local-first knowledge base`, about: t`Block references, backlinks, databases and Markdown, with all notes stored on your NAS.`, port: 6806, mounts: [data('/siyuan/workspace', t`Notes`)], env: [{ key: 'SIYUAN_WORKSPACE_PATH', value: '/siyuan/workspace', label: t`Notes location` }, { key: 'SIYUAN_ACCESS_AUTH_CODE', value: '', label: t`Access password` }, ...ids()], featured: true },
  { id: 'onlyoffice', name: 'ONLYOFFICE', icon: 'onlyoffice', image: 'onlyoffice/documentserver', tag: 'latest', category: t`Productivity`, dev: 'Ascensio System', desc: t`Edit Word, Excel and PowerPoint online`, about: t`Adds online editing and real-time collaboration to cloud drives like Nextcloud and Cloudreve.`, port: 8113, containerPort: 80, mounts: [{ target: '/var/www/onlyoffice/Data', label: t`Data`, dir: 'data' }], env: [{ key: 'JWT_SECRET', value: '', label: t`Connection secret` }], note: t`Downloads about 1 GB and uses over 2 GB of memory. It has no file page of its own. Enter its URL and connection secret in your cloud drive's settings.` },
  { id: 'docuseal', name: 'DocuSeal', icon: 'docuseal', image: 'docuseal/docuseal', tag: 'latest', category: t`Productivity`, dev: 'DocuSeal', desc: t`E-signatures and forms`, about: t`Upload a PDF, drag in signature fields, and send the link to get it signed.`, port: 3011, containerPort: 3000, mounts: [data('/data')] },
  { id: 'nocodb', name: 'NocoDB', icon: 'nocodb', image: 'nocodb/nocodb', tag: 'latest', category: t`Productivity`, dev: 'NocoDB', desc: t`Spreadsheet database`, about: t`Use a database like a spreadsheet, with kanban, calendar, form and gallery views.`, port: 8114, containerPort: 8080, mounts: [data('/usr/app/data')] },
  { id: 'vikunja', name: 'Vikunja', icon: 'vikunja', image: 'vikunja/vikunja', tag: 'latest', category: t`Productivity`, dev: 'Vikunja', desc: t`To-dos and project management`, about: t`Lists, kanban, Gantt charts and reminders, shared with family or colleagues.`, port: 3456, mounts: [{ target: '/app/vikunja/files', label: t`Attachments`, dir: 'files' }, { target: '/db', label: t`Database`, dir: 'db' }], env: [{ key: 'VIKUNJA_SERVICE_SECRET', value: '', label: t`Sign-in secret` }, { key: 'VIKUNJA_CORS_ENABLE', value: 'false', label: t`Allow cross-origin access` }] },
  { id: 'kanboard', name: 'Kanboard', icon: 'kanboard-light', image: 'kanboard/kanboard', tag: 'latest', category: t`Productivity`, dev: 'Kanboard', desc: t`Minimal kanban`, about: t`Drag tasks around and limit work in progress to focus on finishing one thing at a time.`, port: 8115, containerPort: 80, mounts: [data('/var/www/app/data'), { target: '/var/www/app/plugins', label: t`Plugins`, dir: 'plugins' }], note: t`The initial username and password are both admin. Change them after signing in.` },
  { id: 'wikijs', name: 'Wiki.js', icon: 'wikijs', image: 'requarks/wiki', tag: '2', category: t`Productivity`, dev: 'requarks', desc: t`Beautiful team wiki`, about: t`Markdown and visual editing, with permissions, search and version history.`, port: 3012, containerPort: 3000, mounts: [data('/wiki/data')], env: [{ key: 'DB_TYPE', value: 'sqlite', label: t`Database type` }, { key: 'DB_FILEPATH', value: '/wiki/data/db.sqlite', label: t`Database file` }] },
  { id: 'flatnotes', name: 'flatnotes', icon: 'flatnotes', image: 'dullage/flatnotes', tag: 'latest', category: t`Productivity`, dev: 'dullage', desc: t`Folderless Markdown notes`, about: t`Every note is a .md file. Find things with search and tags.`, port: 8116, containerPort: 8080, mounts: [lib('/data', t`Notes folder`, 'Notes')], env: [{ key: 'FLATNOTES_AUTH_TYPE', value: 'password', label: t`Sign-in method` }, { key: 'FLATNOTES_USERNAME', value: 'admin', label: t`Username` }, { key: 'FLATNOTES_PASSWORD', value: '', label: t`Password` }, { key: 'FLATNOTES_SECRET_KEY', value: '', label: t`Sign-in secret` }] },
  { id: 'drawio', name: 'draw.io', icon: 'draw-io.png', image: 'jgraph/drawio', tag: 'latest', category: t`Productivity`, dev: 'JGraph', desc: t`Flowcharts and architecture diagrams`, about: t`A full-featured diagramming tool. Files are saved on your own computer.`, port: 8117, containerPort: 8080, mounts: [], featured: true },
  // —— Lifestyle ——
  { id: 'ezbookkeeping', name: 'ezBookkeeping', icon: 'ezbookkeeping.png', image: 'mayswind/ezbookkeeping', tag: 'latest', category: t`Lifestyle`, dev: 'mayswind', desc: t`Bookkeeping in Chinese, great on phones`, about: t`Multiple accounts and currencies with category stats. Imports Alipay and WeChat statements.`, port: 8118, containerPort: 8080, mounts: [data('/ezbookkeeping/data'), { target: '/ezbookkeeping/storage', label: t`Images@photos`, dir: 'storage' }], env: [{ key: 'EBK_SECURITY_SECRET_KEY', value: '', label: t`Sign-in secret` }], featured: true },
  { id: 'babybuddy', name: 'Baby Buddy', icon: '', image: 'linuxserver/babybuddy', tag: 'latest', category: t`Lifestyle`, dev: LSIO, desc: t`Baby daily log`, about: t`Track feeding, sleep, diapers and growth charts with the whole family.`, port: 8119, containerPort: 8000, mounts: [CONFIG], env: ids(), note: t`The initial username and password are both admin. Change them after signing in.` },
  { id: 'grocy', name: 'Grocy', icon: 'grocy', image: 'linuxserver/grocy', tag: 'latest', category: t`Lifestyle`, dev: LSIO, desc: t`Home pantry and expiration dates`, about: t`See what's in the fridge, what's expiring and what to buy at a glance.`, port: 9283, containerPort: 80, mounts: [CONFIG], env: ids(), note: t`The initial username and password are both admin. Change them after signing in.` },
  { id: 'homebox', name: 'Homebox', icon: 'homebox', image: 'ghcr.io/sysadminsmedia/homebox', tag: 'latest', category: t`Lifestyle`, dev: 'SysAdmins Media', desc: t`Home inventory`, about: t`Snap a photo to record where things are, when you bought them and when the warranty ends.`, port: 7745, mounts: [data('/data')] },
  { id: 'wallos', name: 'Wallos', icon: 'wallos.png', image: 'bellamy/wallos', tag: 'latest', category: t`Lifestyle`, dev: 'ellite', desc: t`Track all your subscriptions`, about: t`See what's charged every month and get reminders before renewals. Supports multiple currencies.`, port: 8282, containerPort: 80, mounts: [{ target: '/var/www/html/db', label: t`Database`, dir: 'db' }, { target: '/var/www/html/images/uploads/logos', label: t`Icons`, dir: 'logos' }], env: ids() },
  { id: 'lubelogger', name: 'LubeLogger', icon: 'lubelogger.png', image: 'ghcr.io/hargata/lubelogger', tag: 'latest', category: t`Lifestyle`, dev: 'hargata', desc: t`Car maintenance and fuel tracking`, about: t`Log fuel, maintenance, repairs and insurance, with mileage-based reminders.`, port: 8121, containerPort: 8080, mounts: [data('/App/data'), { target: '/root/.aspnet/DataProtection-Keys', label: t`Sign-in secret`, dir: 'keys' }], note: OPEN },
  // —— Smart home ——
  { id: 'go2rtc', name: 'go2rtc', icon: 'go2rtc.png', image: 'alexxit/go2rtc', tag: 'latest', category: t`Smart home`, dev: 'AlexxIT', desc: t`Low-latency camera viewing`, about: t`Converts cameras from any brand into streams you can watch in a browser or HomeKit.`, port: 1984, mounts: [CONFIG], ports: ['8554:8554/tcp', '8555:8555/tcp', '8555:8555/udp'], note: OPEN },
  { id: 'openhab', name: 'openHAB', icon: 'openhab', image: 'openhab/openhab', tag: 'latest', category: t`Smart home`, dev: 'openHAB Foundation', desc: t`Veteran smart home platform`, about: t`Supports hundreds of brands and protocols with flexible rules, for tinkerers.`, port: 8122, containerPort: 8080, mounts: [{ target: '/openhab/conf', label: t`Config`, dir: 'conf' }, { target: '/openhab/userdata', label: t`Data`, dir: 'userdata' }, { target: '/openhab/addons', label: t`Plugins`, dir: 'addons' }], env: ids('USER_ID', 'GROUP_ID'), host: t`Finds devices on your local network` },
  { id: 'domoticz', name: 'Domoticz', icon: 'domoticz.png', image: 'domoticz/domoticz', tag: 'stable', category: t`Smart home`, dev: 'Domoticz', desc: t`Lightweight home control`, about: t`Low resource use. Manages switches, sensors and meters with history charts.`, port: 8124, containerPort: 8080, mounts: [data('/opt/domoticz/userdata')], note: t`Initial username admin, password domoticz. Change it after signing in.` },
  // —— Networking ——
  { id: 'searxng', name: 'SearXNG', icon: 'searxng', image: 'searxng/searxng', tag: 'latest', category: t`Networking`, dev: 'SearXNG', desc: t`Metasearch that doesn't track you`, about: t`Searches dozens of engines at once, with no ads and no record of what you searched.`, port: 8125, containerPort: 8080, mounts: [{ target: '/etc/searxng', label: t`Config`, dir: 'config' }, { target: '/var/cache/searxng', label: t`Cache`, dir: 'cache' }], featured: true },
  { id: 'myip', name: 'IPCheck.ing', icon: '', image: 'jason5ng32/myip', tag: 'latest', category: t`Networking`, dev: 'jason5ng32', desc: t`Network checkup toolbox`, about: t`See your public IP, DNS leaks, site reachability and speed on one page.`, port: 18966, mounts: [] },
  { id: 'smokeping', name: 'SmokePing', icon: '', image: 'linuxserver/smokeping', tag: 'latest', category: t`Networking`, dev: LSIO, desc: t`Long-term network latency tracking`, about: t`Continuously measures latency and packet loss to many hosts and charts them, handy when arguing with your ISP.`, port: 8126, containerPort: 80, path: '/smokeping/', mounts: [CONFIG, data('/data')], env: ids() },
  // —— Utilities ——
  { id: 'sun-panel', name: 'Sun-Panel', icon: 'sun-panel', image: 'hslr/sun-panel', tag: 'latest', category: t`Utilities`, dev: 'hslr-s', desc: t`Chinese-language dashboard`, about: t`A good-looking NAS home page. Add icons and change wallpapers with a few clicks, no config files.`, port: 3013, containerPort: 3002, mounts: [{ target: '/app/conf', label: t`Config and data`, dir: 'conf' }], note: t`Initial username admin@sun.cc, password 12345678. Change it after signing in.`, featured: true },
  { id: 'homepage', name: 'Homepage', icon: 'homepage.png', image: 'ghcr.io/gethomepage/homepage', tag: 'latest', category: t`Utilities`, dev: 'gethomepage', desc: t`Start page with service status`, about: t`A config-driven dashboard that shows live data from hundreds of services.`, port: 3014, containerPort: 3000, mounts: [{ target: '/app/config', label: t`Config`, dir: 'config' }], env: [{ key: 'HOMEPAGE_ALLOWED_HOSTS', value: '*', label: t`Allowed hosts` }], note: OPEN },
  { id: 'flame', name: 'Flame', icon: 'flame.png', image: 'pawelmalak/flame', tag: 'latest', category: t`Utilities`, dev: 'pawelmalak', desc: t`Minimal start page`, about: t`Apps and bookmarks on one page, with a search bar and weather.`, port: 5005, mounts: [data('/app/data')], env: [{ key: 'PASSWORD', value: '', label: t`Password` }] },
  { id: 'glances', name: 'Glances', icon: 'glances-light', image: 'nicolargo/glances', tag: 'latest', category: t`Utilities`, dev: 'nicolargo', desc: t`System usage at a glance`, about: t`See CPU and memory usage live in your browser.`, port: 61208, mounts: [], env: [{ key: 'GLANCES_OPT', value: '-w', label: t`Startup arguments` }], note: OPEN },
  { id: 'mazanoke', name: 'Mazanoke', icon: 'mazanoke.png', image: 'ghcr.io/civilblur/mazanoke', tag: 'latest', category: t`Utilities`, dev: 'civilblur', desc: t`Image compression and conversion`, about: t`Compress images and convert HEIC to JPG, all in the browser with nothing uploaded.`, port: 3474, containerPort: 80, mounts: [] },
  { id: 'firefox', name: 'Firefox', icon: 'firefox', image: 'jlesage/firefox', tag: 'latest', category: t`Utilities`, dev: 'jlesage', desc: t`A browser that runs on your NAS`, about: t`Open the same browser from any device, with pages and sign-ins kept on the NAS.`, port: 5805, containerPort: 5800, mounts: [CONFIG], env: [...GUI, { key: 'VNC_PASSWORD', value: '', label: t`Access password` }], shm: 1024, note: t`Access passwords can be up to 8 characters. Anything longer is ignored.` },
  { id: 'bark', name: 'Bark', icon: 'bark.png', image: 'finab/bark-server', tag: 'latest', category: t`Utilities`, dev: 'Finb', desc: t`Push notifications to iPhone`, about: t`Works with the Bark app from the App Store to push messages to your iPhone with a single request.`, port: 8127, containerPort: 8080, mounts: [data('/data')], note: t`No web interface. Add the server URL in the Bark app on your phone.` },
  // —— Developer ——
  { id: 'qinglong', name: t`Qinglong`, icon: '', image: 'whyour/qinglong', tag: 'latest', category: t`Developer`, dev: 'whyour', desc: t`Run scripts on a schedule`, about: t`Manage scheduled Python, JavaScript and Shell tasks, with logs and notifications.`, port: 5700, mounts: [data('/ql/data')], featured: true },
  { id: 'wordpress', name: 'WordPress', icon: 'wordpress', image: 'wordpress', tag: 'latest', category: t`Developer`, dev: 'WordPress.org', desc: t`The most popular website builder`, about: t`Blogs, company sites and portfolios, with a huge range of themes and plugins.`, port: 8128, containerPort: 80, mounts: [data('/var/www/html', t`Website files`)], env: [{ key: 'WORDPRESS_DB_PASSWORD', value: '', label: t`Database password` }], note: t`Also installs a MariaDB database.`,
    extra: 'depends_on:\n  db:\n    condition: service_healthy',
    more: (dir, secret) => `
  db:
    image: mariadb:11
    environment:
      MARIADB_DATABASE: wordpress
      MARIADB_USER: wordpress
      MARIADB_PASSWORD: "${secret}"
      MARIADB_RANDOM_ROOT_PASSWORD: "1"
    volumes:
      - ${JSON.stringify(`${dir}/db:/var/lib/mysql`)}
    healthcheck:
      test: ["CMD", "healthcheck.sh", "--connect", "--innodb_initialized"]
      interval: 5s
      timeout: 5s
      retries: 60
      start_period: 30s
    restart: unless-stopped
`,
  },
  { id: 'halo', name: 'Halo', icon: '', image: 'halohub/halo', tag: '2', category: t`Developer`, dev: 'Halo', desc: t`Easy blogging platform popular in China`, about: t`A modern site builder with a pleasant editor and many Chinese themes in its app store.`, port: 8101, containerPort: 8090, path: '/console', mounts: [data('/root/.halo2')] },
  { id: 'jupyter', name: 'Jupyter', icon: 'jupyter', image: 'quay.io/jupyter/scipy-notebook', tag: 'latest', category: t`Developer`, dev: 'Project Jupyter', desc: t`Python in the browser`, about: t`Notebooks where you write and run code as you go, with pandas, matplotlib and other data libraries built in.`, port: 8889, containerPort: 8888, mounts: [lib('/home/jovyan/work', t`Notebooks folder`, 'Code')], env: [{ key: 'JUPYTER_TOKEN', value: '', label: t`Password` }], note: t`Downloads about 1.3 GB.` },
  { id: 'opengist', name: 'Opengist', icon: 'opengist-light', image: 'ghcr.io/thomiceli/opengist', tag: 'latest', category: t`Developer`, dev: 'thomiceli', desc: t`Your own code snippet library`, about: t`Save and share code like GitHub Gist, with history for every change.`, port: 6157, mounts: [data('/opengist')], env: ids('UID', 'GID') },
  { id: 'cyberchef', name: 'CyberChef', icon: 'cyberchef', image: 'ghcr.io/gchq/cyberchef', tag: 'latest', category: t`Developer`, dev: 'GCHQ', desc: t`Encode, encrypt, process data`, about: t`Chain hundreds of data operations like a recipe, all running in the browser.`, port: 8129, containerPort: 8080, mounts: [] },
  { id: 'cloudbeaver', name: 'CloudBeaver', icon: 'cloudbeaver', image: 'dbeaver/cloudbeaver', tag: 'latest', category: t`Developer`, dev: 'DBeaver', desc: t`DBeaver on the web`, about: t`Connect to and manage databases in the browser: write SQL, edit data and export tables.`, port: 8978, mounts: [{ target: '/opt/cloudbeaver/workspace', label: t`Config and data`, dir: 'workspace' }] },
  { id: 'phpmyadmin', name: 'phpMyAdmin', icon: 'phpmyadmin', image: 'phpmyadmin', tag: 'latest', category: t`Developer`, dev: 'phpMyAdmin', desc: t`MySQL admin tool`, about: t`The classic web admin tool for MySQL and MariaDB.`, port: 8131, containerPort: 80, mounts: [], env: [{ key: 'PMA_ARBITRARY', value: '1', label: t`Allow choosing a server at sign-in` }] },
  { id: 'redisinsight', name: 'Redis Insight', icon: 'redis', image: 'redis/redisinsight', tag: 'latest', category: t`Developer`, dev: 'Redis', desc: t`Redis admin tool`, about: t`Browse keys, run commands and analyze memory. Made by Redis.`, port: 5540, mounts: [data('/data')], note: OPEN },
  { id: 'influxdb', name: 'InfluxDB', icon: 'influxdb', image: 'influxdb', tag: '2', category: t`Developer`, dev: 'InfluxData', desc: t`Time series database`, about: t`Stores sensor and monitoring data with built-in charts. Often paired with Home Assistant and Grafana.`, port: 8132, containerPort: 8086, mounts: [data('/var/lib/influxdb2'), { target: '/etc/influxdb2', label: t`Config`, dir: 'config' }] },
  // popular newer apps
  { id: 'moviepilot', name: 'MoviePilot', icon: 'moviepilot.png', image: 'jxxghp/moviepilot-v3', tag: 'latest', category: t`Downloads`, dev: 'jxxghp', desc: t`Subscribe to shows and organize your library`, about: t`Follows the movies and shows you subscribe to, sends them to your download client, then renames and files them for your media server.`, port: 3017, containerPort: 3000, mounts: [lib('/media', t`Media library`, 'Movies'), CONFIG, { target: '/moviepilot/.cloakbrowser', label: t`Browser data`, dir: 'browser' }], env: ids(), note: t`Create the admin account on first visit.` },
  { id: 'gopeed', name: 'Gopeed', icon: '/api/v1/icon?image=liwei2633/gopeed', image: 'liwei2633/gopeed', tag: 'latest', category: t`Downloads`, dev: 'GopeedLab', desc: t`Fast downloads for links and torrents`, about: t`A modern download manager for HTTP, BitTorrent and magnet links, with extensions and a clean web page.`, port: 9999, mounts: [lib('/app/Downloads', t`Downloads folder`, 'Downloads'), data('/app/storage')], env: [{ key: 'GOPEED_USERNAME', value: 'admin', label: t`Username` }, { key: 'GOPEED_PASSWORD', value: '', label: t`Password` }, ...ids()] },
  { id: 'cwa', name: 'Calibre-Web Automated', icon: 'calibre-web', image: 'crocodilestick/calibre-web-automated', tag: 'latest', category: t`Reading`, dev: 'crocodilestick', desc: t`Ebook library that files new books itself`, about: t`Calibre-Web with automatic import: drop books into a folder and they are converted, tagged and added to your library.`, port: 8136, containerPort: 8083, mounts: [lib('/calibre-library', t`Library folder`, 'Library'), lib('/cwa-book-ingest', t`Drop folder for new books`, 'New books'), CONFIG], env: ids(), note: t`Sign in with admin and the password admin123, then change it. Books in the drop folder are removed after they are added.` },
  { id: 'reader', name: t`Reader`, icon: 'reader.png', image: 'hectorqin/reader-pro', tag: 'latest', category: t`Reading`, dev: 'hectorqin', desc: t`Read books and comics on any screen`, about: t`A reading site for your ebooks and comics, with reading progress kept in sync across phones, tablets and computers.`, port: 5888, mounts: [lib('/books', t`Books folder`, 'Books'), data('/data')], note: t`The first account you register becomes the admin.` },
  { id: 'speedtest-tracker', name: 'Speedtest Tracker', icon: '/api/v1/icon?image=linuxserver/speedtest-tracker', image: 'linuxserver/speedtest-tracker', tag: 'latest', category: t`Networking`, dev: 'Alex Justesen', desc: t`Track your internet speed over time`, about: t`Runs speed tests on a schedule and charts your download, upload and ping, so you can see when your connection slows down.`, port: 8137, containerPort: 80, mounts: [CONFIG], env: [{ key: 'APP_KEY', value: '', label: t`Encryption key` }, { key: 'APP_URL', value: '', label: t`Address you open it at` }, ...ids()], note: t`Sign in with admin@example.com and the password password, then change them.` },
  { id: 'komari', name: 'Komari', icon: 'komari.png', image: 'ghcr.io/komari-monitor/komari', tag: 'latest', category: t`Utilities`, dev: 'Komari', desc: t`Lightweight server monitoring`, about: t`Watches the CPU, memory, traffic and uptime of all your servers on one status page. Each server runs a small agent.`, port: 25774, mounts: [data('/app/data')], note: t`Create the admin account on first visit.` },
  { id: 'omni-tools', name: 'OmniTools', icon: '/api/v1/icon?image=iib0011/omni-tools', image: 'iib0011/omni-tools', tag: 'latest', category: t`Utilities`, dev: 'iib0011', desc: t`Everyday tools for images, PDFs and text`, about: t`Resize and convert images, merge and split PDFs, format text and much more, all in the browser without uploading anywhere.`, port: 8138, containerPort: 80, mounts: [] },
  { id: 'termix', name: 'Termix', icon: '/api/v1/icon?image=ghcr.io/lukegus/termix', image: 'ghcr.io/lukegus/termix', tag: 'latest', category: t`Developer`, dev: 'Termix', desc: t`SSH and remote desktops in the browser`, about: t`Keeps your SSH, RDP and VNC connections in one place, with tabs, file transfer and saved logins.`, port: 8139, containerPort: 8080, mounts: [data('/app/data')], note: t`Create the admin account on first visit.` },
  // —— AI ——
  { id: 'new-api', name: 'New API', icon: 'new-api.png', image: 'calciumion/new-api', tag: 'latest', category: 'AI', dev: 'QuantumNous', desc: t`One gateway for all AI APIs`, about: t`Combines many model providers into one API, with key management and usage stats.`, port: 3015, containerPort: 3000, mounts: [data('/data')], note: t`Set up the admin account on first open.` },
  { id: 'whisper', name: 'Whisper ASR', icon: '', image: 'onerahmet/openai-whisper-asr-webservice', tag: 'latest', category: 'AI', dev: 'ahmetoner', desc: t`Speech to text`, about: t`Upload recordings or videos and turn them into text or subtitles. Supports Chinese and runs entirely on your NAS.`, port: 9002, containerPort: 9000, path: '/docs', mounts: [{ target: '/root/.cache', label: t`Model@ai`, dir: 'cache' }], env: [{ key: 'ASR_ENGINE', value: 'faster_whisper', label: t`Recognition engine` }, { key: 'ASR_MODEL', value: 'base', label: t`Model size` }], note: t`${OPEN} First start downloads the model.` },
  { id: 'kokoro', name: 'Kokoro TTS', icon: '', image: 'ghcr.io/remsky/kokoro-fastapi-cpu', tag: 'latest', category: 'AI', dev: 'remsky', desc: t`Text to speech`, about: t`Natural speech synthesis with no GPU needed. Preview and download right in the web page.`, port: 8881, containerPort: 8880, path: '/web', mounts: [], note: t`${OPEN} Downloads about 1.5 GB.` },
  // —— Games ——
  { id: 'minecraft', name: 'Minecraft', icon: 'minecraft.png', image: 'itzg/minecraft-server', tag: 'latest', category: t`Games`, dev: 'itzg', desc: t`Minecraft Java Edition server`, about: t`A private server for family and friends, with saves on your own NAS.`, port: 25565, mounts: [data('/data', t`Saves`)], env: [{ key: 'EULA', value: '', label: t`Agree to EULA` }, { key: 'MEMORY', value: '1500M', label: t`Memory limit` }, ...ids('UID', 'GID')], note: t`Read minecraft.net/eula first. If you agree, set "Agree to EULA" to TRUE, or it won't start. No web interface. Add the server address in the game.` },
  { id: 'retroassembly', name: 'RetroAssembly', icon: '', image: 'arianrhodsandlot/retroassembly', tag: 'latest', category: t`Games`, dev: 'arianrhodsandlot', desc: t`Retro game cabinet on the web`, about: t`Organize your old games and play them in the browser, with progress saved automatically.`, port: 8133, containerPort: 8000, mounts: [data('/app/data', t`Games and saves`)], featured: true },
  { id: 'webrcade', name: 'webЯcade', icon: '', image: 'webrcade/webrcade', tag: 'latest', category: t`Games`, dev: 'webrcade', desc: t`An arcade in your browser`, about: t`Turn your games into playlists playable in browsers on TVs, phones and consoles.`, port: 8134, containerPort: 80, mounts: [{ target: '/var/www/html/content', label: t`Games`, dir: 'content' }], note: OPEN },
]

/** Variables that need a random password */
const SECRETS = ['DB_PASSWORD', 'GOPEED_PASSWORD', 'PHOTOPRISM_ADMIN_PASSWORD', 'PASS', 'PASSWORD', 'DUPLICATI__WEBSERVICE_PASSWORD', 'GOTIFY_DEFAULTUSER_PASS', 'ACCESS_CODE', 'WORDPRESS_DB_PASSWORD', 'LD_SUPERUSER_PASSWORD', 'FLATNOTES_PASSWORD', 'SIYUAN_ACCESS_AUTH_CODE', 'JWT_SECRET', 'JUPYTER_TOKEN', 'VNC_PASSWORD']
/** 64 hex digits */
const newKey = () => [...crypto.getRandomValues(new Uint8Array(32))].map((b) => b.toString(16).padStart(2, '0')).join('')
/** Laravel's key: base64: and 32 random bytes */
const laravelKey = () => `base64:${btoa(String.fromCharCode(...crypto.getRandomValues(new Uint8Array(32))))}`
export const initialEnv = (a: CatalogApp) =>
  (a.env ?? []).map((e) => ({
    ...e,
    value: SECRETS.includes(e.key) ? newPassword() : e.key === 'APP_KEY' ? laravelKey() : /(ENCRYPTION_KEY|SECRET_KEY|SERVICE_SECRET)$/.test(e.key) ? newKey() : e.value,
  }))

/** Fixed settings an app needs, such as how to reach its companion database */
const FIXED: Record<string, string[]> = {
  qbittorrent: ['TORRENTING_PORT=6882'], // 6881 is where the built-in Downloads app listens
  koel: ['DB_CONNECTION=mysql', 'DB_HOST=database', 'DB_USERNAME=koel', 'DB_DATABASE=koel'],
  dispatcharr: ['DISPATCHARR_ENV=aio', 'REDIS_HOST=localhost', 'CELERY_BROKER_URL=redis://localhost:6379/0'],
  iptvnator: ['BACKEND_URL=/api', 'IPTVNATOR_STORAGE=server'],
  moviepilot: ['NGINX_PORT=3000', 'PORT=3001'],
  'speedtest-tracker': ['DB_CONNECTION=sqlite'],
  termix: ['PORT=8080'],
  immich: ['DB_HOSTNAME=database', 'DB_USERNAME=postgres', 'DB_DATABASE_NAME=immich', 'REDIS_HOSTNAME=redis'], wordpress: ['WORDPRESS_DB_HOST=db', 'WORDPRESS_DB_USER=wordpress', 'WORDPRESS_DB_NAME=wordpress'] }

/** YAML string; compose substitutes $, so it is written twice to mean itself */
const q = (s: string) => JSON.stringify(s.replaceAll('$', '$$$$'))

type Config = { name: string; port: string; host?: boolean; mounts: { host: string; target: string }[]; env: { key: string; value: string }[] }
const zone = () => Intl.DateTimeFormat().resolvedOptions().timeZone

/** Single-container apps are created directly, without Compose */
export const appFor = (a: CatalogApp, cfg: Config): App => ({
  name: cfg.name,
  image: `${a.image}:${a.tag}`,
  // on the host network the app is reached at its own ports; they are still listed so the NAS knows where its page is
  ports: [`${cfg.port}:${a.portEnv ? cfg.port : (a.containerPort ?? a.port)}`, ...(a.ports ?? [])].map((p) => {
    const [host, container, proto = 'tcp'] = p.split(/[:/]/)
    return { host: cfg.host ? +container : +host, container: +container, proto, ip: '' }
  }),
  mounts: cfg.mounts.map((m) => ({ source: m.host, target: m.target, ro: false })),
  env: [`TZ=${zone()}`, ...(FIXED[a.id] ?? []), ...(a.portEnv ? [`${a.portEnv}=${cfg.port}`] : []), ...cfg.env.filter((e) => e.value).map((e) => `${e.key}=${e.value}`)],
  restart: 'unless-stopped',
  memory: 0,
  network: cfg.host ? 'host' : 'bridge',
  ip: '',
  start: true,
  user: a.user ?? '',
  shm: (a.shm ?? 0) * 1024 ** 2,
  cmd: a.cmd ?? [],
})

export function composeFor(a: CatalogApp, cfg: Config & { dir: string }) {
  const env = [['TZ', zone()], ...(FIXED[a.id] ?? []).map((e) => e.split('=')), ...cfg.env.map((e) => [e.key, e.value])]
  const main = [
    'services:',
    `  ${cfg.name}:`,
    `    container_name: ${cfg.name}`,
    `    image: ${a.image}:${a.tag}`,
    ...(a.extra ?? '').split('\n').filter(Boolean).map((l) => `    ${l}`),
    '    ports:',
    ...[`${cfg.port}:${a.containerPort ?? a.port}`, ...(a.ports ?? [])].map((p) => `      - ${q(p)}`),
    '    volumes:',
    ...cfg.mounts.map((m) => `      - ${q(`${m.host}:${m.target}`)}`),
    '    environment:',
    ...env.map(([k, v]) => `      ${k}: ${q(v)}`),
    '    restart: unless-stopped',
    '',
  ].join('\n')
  return main + (a.more?.(cfg.dir, cfg.env.find((e) => e.key.endsWith('DB_PASSWORD'))?.value.replaceAll('$', '$$$$') ?? '') ?? '')
}

export const repoOf = (image: string) => image.replace(/@.*$/, '').replace(/:[^/]*$/, '').replace(/^(docker\.io\/(library\/)?|(lscr|ghcr)\.io\/(?=linuxserver\/))/, '')

/** Common images that aren't in the store */
const COMMON: [RegExp, string][] = [
  [/postgres|pgvector/, 'postgresql'], [/valkey/, 'valkey'], [/redis/, 'redis'], [/mariadb/, 'mariadb'], [/mysql/, 'mysql'], [/^nginx$/, 'nginx'], [/adguard/, 'adguard-home'],
  [/qbittorrent/, 'qbittorrent'], [/nextcloud/, 'nextcloud'], [/arcane/, 'arcane'], [/openspeedtest/, 'openspeedtest'], [/prometheus/, 'prometheus'], [/immich/, 'immich'],
]
/** Names that have a bundled icon; for the rest the backend looks in a public icon library */
export const iconOf = (image: string) => {
  const repo = repoOf(image)
  return CATALOG.find((a) => a.image === repo)?.icon ?? COMMON.find(([re]) => re.test(repo))?.[1] ?? `/api/v1/icon?image=${encodeURIComponent(image)}`
}

/** Icons of YesNAS's own apps, by project name (the app's id); filled from the release center's list, see useOwnIcons */
export const ownIcons: Record<string, string> = {}
export const ownIcon = (project?: string) => (project ? ownIcons[project] : undefined)

const BACKING = /postgres|pgvector|valkey|redis|mariadb|mysql|mongo/
/** A project uses the main app's icon, not the database's */
export const projectIcon = (cs: Container[]) => {
  const own = ownIcon(cs[0]?.project)
  if (own) return own
  const main = cs.find((c) => CATALOG.some((a) => a.image === repoOf(c.image))) ?? cs.find((c) => !BACKING.test(c.image)) ?? cs[0]
  return main && iconOf(main.image)
}

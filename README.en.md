# NovaLink New API

NovaLink builds on [QuantumNous/new-api](https://github.com/QuantumNous/new-api) and adds upstream cost analysis, user operations, referral payouts, site documentation, and support tickets for gateway operators.

[Live gateway](https://newapi.it120.cloud) · [NovaLink releases](https://github.com/zsz2018/NovaLink-new-api/releases) · [Report an issue](https://github.com/zsz2018/NovaLink-new-api/issues) · [简体中文](./README.md)

[Upstream monitoring](#novalink-monitor) · [User operations](#novalink-operations) · [Referral commissions](#novalink-referrals) · [Site documentation](#novalink-docs) · [Support tickets](#novalink-support) · [User notifications](#novalink-notifications) · [Client integrations](#novalink-extras) · [Console locations](#novalink-entries) · [Deployment](#novalink-deployment) · [Upstream project](#upstream-reference)

<a id="novalink-monitor"></a>

### Upstream monitoring and margin comparison

- Manage upstream sites and accounts, currencies, exchange rates, and top-up conversion settings. The server encrypts stored credentials. Administrators can check whether paired browsers are online and revoke device access.
- Pair the separate NovaLink Browser Bridge extension to record browser steps, map response fields, and preview the results. Run collections manually or on an account schedule, resume after manual verification, and review diagnostics and historical snapshots.
- Collect account identity, balances, groups, and multipliers from authorized upstream browser sessions, with optional model prices and top-up records. Use the New API or Sub2API adapter, or configure field mappings for other sites with optional AI assistance. The extension sends structured results and keeps raw responses in memory for the duration of the task.
- Configure one backup address per site. If the primary becomes unavailable during a task, collection can switch once and authenticate again at the backup. The operator confirms before the task repeats actions other than login or requests that are not read-only. Snapshots record the address used for collection.
- Map local models and groups to upstream procurement channels and compare selling prices with procurement costs for the same usage scenario. The comparison supports token, per-request, tiered, and supported native pricing expressions. Administrators can opt in to reviewed reference prices when procurement quotes are missing, and filter the channel cost bindings.
- **Sync channel models and availability.** Sync a full model directory or allowlist only models confirmed by the channel endpoint. For other sites, configure and verify a separate model directory. Channels bound to New API can pause when their upstream group is confirmed unavailable and resume after the group returns and a channel probe succeeds.
- **Manage monitoring history.** Browse jobs, snapshots, and model sync history by page, and configure automatic cleanup of model sync records.
- **Enable automatic repricing per local group.** Open **Automatic group repricing** beside **Models and estimated profit** and set the group's minimum model margin. The monitor uses the current usage scenario and **Include operating costs** setting to check every model and displayed price tier across the group's enabled channels. It raises the group multiplier when a margin falls below the minimum. When a verified upstream price decrease lowers the required multiplier, the monitor can reduce it proportionally while preserving the minimum margin.
- **Verify prices and review repricing history.** Missing or unverifiable required prices and official reference estimates block repricing. In the right-side panel, administrators can expand or collapse the price verification details and review the before-and-after multipliers and margins, the tier that determined the decision, and the associated collection snapshots.
- **Publish one announcement per batch.** When a monitoring batch changes selling prices or model availability, one site announcement lists the multiplier changes, affected models, and enabled and disabled models by local group. A model is listed as disabled when it loses its last usable channel in that group and as enabled when a usable channel returns. The existing announcement visibility setting applies. Administrators can edit generated announcements and restore the original text.

> Upstream monitoring and the browser extension are still in development. Collection requires a matching extension, `UPSTREAM_MONITOR_KEY`, and device pairing by a root administrator.

<a id="novalink-operations"></a>

### User operations and contribution levels

- Track activity, registration conversion, first and repeat purchases, wallet balances, debt, and usage and invitation rankings. Reports show verified payments by provider, payment method, and original currency. Day 1, 7, and 30 usage retention includes users whose measurement dates have ended and have complete usage records.
- Annual contribution levels count 100% of a user's verified net external wallet top-ups and 50% of the equivalent top-ups made by their direct referrals. Contributions count for 365 days from credit. Automatic levels are reviewed on January 1 in Beijing time, and users can earn upgrades during the year.
- Manage recharge and gift codes separately. Eligible recharge-code redemptions count toward contribution levels and first-purchase eligibility. Gift codes only credit the wallet and do not count as purchases or qualify for first-purchase rewards.
- Configure separate rewards for first purchases and first subscriptions. Wallet top-ups and eligible redemption codes share one lifetime first-purchase reward. Registration and invitation rewards are issued immediately, with separate amounts for the inviter and invitee.
- Root administrators can manage contribution levels and earnings holds, and pause, resume, cancel, or retry rewards that have yet to be issued. Administrators can search users and usage logs by exact user ID and bulk-enable, disable, or add quota to users. The margin comparison can also show an operating net profit estimate based on the last 30 complete Beijing calendar days.

<a id="novalink-referrals"></a>

### Referral commissions and withdrawals

- Choose between pausing new commissions, earning commission on eligible direct referrals' wallet purchases, or earning commission as direct referrals spend eligible verified wallet credits.
- Each eligible wallet credit retains its referral relationship, policy, level, commission rate, and release delay at the time of credit. Users can view pending, available, and held earnings, as well as commission and withdrawal history.
- When switching from consumption to purchase commissions, a root administrator can preview and confirm settlement of the remaining eligible credits under their original terms. The buyer keeps those credits available in their wallet.
- Users can move available earnings to their spending wallet or request a withdrawal. A withdrawal holds the required balance and locks the CNY quote. A root administrator claims the request, makes the manual payout, and records its payment reference.

> Weighted contribution levels require a root administrator to publish an enabled multi-level policy. New commissions, first-purchase rewards, first-subscription rewards, and withdrawals are off by default.

<a id="novalink-docs"></a>

### Site documentation

- Visitors can browse published Markdown articles at `/docs`, search by title or group, and switch articles in the same reader. The reader includes a mobile table of contents, heading navigation, and controls to copy section links and code snippets.
- Root administrators can manage document groups and ordering, preview edits, save drafts, publish articles, and unpublish them. Readers see the last published version while drafts are being edited. Article URLs stay fixed after first publication.

<a id="novalink-support"></a>

### Support tickets and reports

- Signed-in users can open tickets about API errors, accounts, payments, feature requests, and reports. For API errors, users can enter a request ID directly or search for and select a request record. Users can track progress and reply within an open ticket.
- Administrators can filter by category or status, reply, mark tickets complete, close them, and reopen them. Sidebar badges show tickets waiting for a reply and notify users when their tickets are completed.

<a id="novalink-notifications"></a>

### User notifications and low-balance reminders

- In **Profile → Notification Method**, set a personal low-balance threshold and select one delivery method. A reminder fires once when the balance drops below the threshold and can fire again after the balance recovers. Enabled administrator notifications use the same delivery method.
- In addition to email, generic Webhook, Bark, and Gotify, choose from WeCom, Feishu, Telegram, DingTalk, Slack, Discord, ntfy, and Pushover.
- After saving one of the eight added methods, send a test message that contains no real balance and does not count against live reminder limits. Credentials are encrypted at rest and are not shown after saving. The current source uses the existing `CRYPTO_SECRET`, or `SESSION_SECRET` when unset, so no new deployment variable is needed.

<a id="novalink-extras"></a>

### Client integrations and maintenance

- Pin up to three chat presets as API key import shortcuts. The full preset list remains available in the menu, and administrators can edit presets visually or in JSON.
- Import an API key configuration into CC Switch for clients such as Claude Code, Codex, and Gemini CLI. Choose the app, name the configuration, and select a model if needed. Confirm the import in CC Switch v4.0.47 or later.
- Set periodic quota resets for individual API keys, for example to give each employee a separate key and recurring budget. Enable price-increase protection to pause a key for the affected group when the group price rises.
- After creating a key, choose and copy the API address from the confirmation dialog. You can also open AstrLink with a prefilled provider configuration from the API keys list.
- Fetch the upstream model list when creating or editing a VolcEngine channel, then choose which models to enable.
- Read full multiline API key group descriptions in the picker and after selecting a group. Administrators can check the current NovaLink version and open the release notes from the console header.

<a id="novalink-entries"></a>

### Console locations

| Task | Location | Access |
| --- | --- | --- |
| Configure upstream collection and compare margins | Upstream Monitoring · `/upstream-monitor` | Root administrator |
| Review user operations and manage rewards or withdrawals | User Management → Operations Overview · `/users` | Administrators with access. Configuration and payouts require a root administrator |
| Review contribution levels, commissions, and withdrawals | Wallet → Referral Program · `/wallet` | Signed-in users |
| Search and read published documentation | Site Documentation · `/docs` | Visitors and signed-in users |
| Edit and publish documentation | Site & Branding → Site Documentation · `/system-settings/site/docs` | Root administrator |
| Submit tickets and view replies | My Tickets · `/support-tickets` | Signed-in users |
| Review and handle tickets | Ticket Management · `/admin/support-tickets` | Administrator |
| Configure low-balance reminders and send test notifications | Profile → Notification Method · `/profile` | Signed-in users |
| Configure API key import shortcuts | System Settings → Content → Chat Presets · `/system-settings/content/chat` | Root administrator |
| Import into CC Switch or use chat presets | API Keys · `/keys` | Signed-in users |

<a id="novalink-deployment"></a>

### Deploy NovaLink

Download the Windows x64 package from [NovaLink releases](https://github.com/zsz2018/NovaLink-new-api/releases), or build from this repository. For Docker, run `docker build -t novalink-new-api:local .` in the repository root, then set the `new-api` service's image in the [Compose configuration](./docker-compose.yml) to `novalink-new-api:local`.

The [NovaLink deployment guide in Chinese](./README.md#novalink-deployment) covers configuration to preserve across upgrades, the shared payment credential key, and Alipay AI Pay setup and migration.

---

<a id="upstream-reference"></a>

<div align="center">

![new-api](/web/public/logo.png)

# New API

**An AI gateway for models, applications, and agents**

<p align="center">
  <a href="./README.zh_CN.md">简体中文</a> |
  <a href="./README.zh_TW.md">繁體中文</a> |
  <strong>English</strong> |
  <a href="./README.fr.md">Français</a> |
  <a href="./README.ja.md">日本語</a>
</p>

<p align="center">
  <a href="https://raw.githubusercontent.com/Calcium-Ion/new-api/main/LICENSE">
    <img src="https://img.shields.io/github/license/Calcium-Ion/new-api?color=brightgreen" alt="license">
  </a>
  <a href="https://github.com/Calcium-Ion/new-api/releases/latest">
    <img src="https://img.shields.io/github/v/release/Calcium-Ion/new-api?color=brightgreen&include_prereleases" alt="release">
  </a>
  <a href="https://github.com/users/Calcium-Ion/packages/container/package/new-api">
    <img src="https://img.shields.io/badge/docker-ghcr.io-blue" alt="docker">
  </a>
  <a href="https://hub.docker.com/r/CalciumIon/new-api">
    <img src="https://img.shields.io/badge/docker-dockerHub-blue" alt="docker">
  </a>
  <a href="https://atomgit.com/QuantumNous/new-api" target="_blank">
    <img alt="AtomGit G-Star" src="https://atomgit.com/QuantumNous/new-api/star/badge.svg"/>
  </a>
</p>

<p align="center">
  <a href="https://trendshift.io/repositories/20180" target="_blank">
    <img src="https://trendshift.io/api/badge/repositories/20180" alt="QuantumNous%2Fnew-api | Trendshift" style="width: 250px; height: 55px;" width="250" height="55"/>
  </a>
  <br>
  <a href="https://hellogithub.com/repository/QuantumNous/new-api" target="_blank">
    <img src="https://api.hellogithub.com/v1/widgets/recommend.svg?rid=539ac4217e69431684ad4a0bab768811&claim_uid=tbFPfKIDHpc4TzR" alt="Featured｜HelloGitHub" style="width: 250px; height: 54px;" width="250" height="54" />
  </a>
  <a href="https://atomgit.com/QuantumNous/new-api" target="_blank">
    <img alt="AtomGit G-Star" src="https://atomgit.com/QuantumNous/new-api/star/new_badge.svg" width="250" height="55" />
  </a>
</p>

<p align="center">
  <a href="#screenshots">Screenshots</a> •
  <a href="#capabilities">Capabilities</a> •
  <a href="#quick-start">Quick start</a> •
  <a href="#deployment">Deployment</a> •
  <a href="#development">Development</a> •
  <a href="#documentation">Documentation</a>
</p>

</div>

---

## 📝 Project Description

New API is a self-hosted AI gateway for applications, agents, and teams. Connect upstream model services, expose a consistent API to your clients, and manage routing, access, usage, and costs in one place.

Use it to share authorized model access across a team, switch providers without configuring every client again, or operate a private multi-model service with a web console. Upstreams include OpenAI, Anthropic, Google Gemini, Azure OpenAI, AWS Bedrock, Vertex AI, DeepSeek, Qwen, and other compatible services.

> [!NOTE]
> This is an open-source project developed based on [One API](https://github.com/songquanpeng/one-api)

<!-- -->

> [!IMPORTANT]
> - This project is intended solely for lawful and authorized AI API gateway, organization-level authentication, multi-model management, usage analytics, cost accounting, and private deployment scenarios.
> - Users must lawfully obtain upstream API keys, accounts, model services, and interface permissions, and must comply with upstream terms of service and applicable laws and regulations.
> - Users should ensure their use complies with upstream terms of service and applicable laws and regulations.
> - When providing generative AI services to the public, users should comply with applicable regulatory requirements and fulfill all filing, licensing, content safety, real-name verification, log retention, tax, and upstream authorization obligations required by their jurisdiction.

<!-- -->

> [!WARNING]
> When operating this project as a public generative AI service or API resale service, users should first complete all required filing, licensing, content safety, real-name verification, log retention, tax, payment, and upstream authorization obligations.

---

<a id="screenshots"></a>

## Screenshots

Accounts, channels, plugin installation states, usage, prices, and costs shown below are simulated data. The marketplace displays the official plugin catalog. Click an image to view it at full size.

| Usage dashboard | Plugin marketplace |
| --- | --- |
| [![Usage dashboard with simulated requests, costs, and performance metrics](assets/screenshots/dashboard.en.jpg)](assets/screenshots/dashboard.en.jpg) | [![Official plugin marketplace with simulated installation status](assets/screenshots/plugin-marketplace.en.jpg)](assets/screenshots/plugin-marketplace.en.jpg) |
| **Model square** | **Usage logs** |
| [![Model square with simulated model pricing and availability](assets/screenshots/models.en.jpg)](assets/screenshots/models.en.jpg) | [![Usage logs with simulated tokens, costs, and response times](assets/screenshots/usage-logs.en.jpg)](assets/screenshots/usage-logs.en.jpg) |

---

## 🤝 Trusted Partners

<p align="center">
  <em>No particular order</em>
</p>

<p align="center">
  <a href="https://www.cherry-ai.com/" target="_blank">
    <img src="./docs/images/cherry-studio.png" alt="Cherry Studio" height="80" />
  </a>
  <a href="https://bda.pku.edu.cn/" target="_blank">
    <img src="./docs/images/pku.png" alt="Peking University" height="80" />
  </a>
  <a href="https://www.aliyun.com/" target="_blank">
    <img src="./docs/images/aliyun.png" alt="Alibaba Cloud" height="80" />
  </a>
  <a href="https://io.net/" target="_blank">
    <img src="./docs/images/io-net.png" alt="IO.NET" height="80" />
  </a>
</p>

---

## 🙏 Special Thanks

<p align="center">
  <a href="https://www.jetbrains.com/?from=new-api" target="_blank">
    <img src="https://resources.jetbrains.com/storage/products/company/brand/logos/jb_beam.png" alt="JetBrains Logo" width="120" />
  </a>
</p>

<p align="center">
  <strong>Thanks to <a href="https://www.jetbrains.com/?from=new-api">JetBrains</a> for providing free open-source development license for this project</strong>
</p>

---

<a id="capabilities"></a>

## Capabilities

| Area | What you can do |
| --- | --- |
| Model access | Use OpenAI Chat Completions, Responses, Anthropic Messages, and Gemini APIs; stream responses and use tools, reasoning, and multimodal inputs where supported |
| Routing | Configure model mappings, channel priorities and weights, retries, channel affinity, and multiple upstream keys |
| Usage and costs | Manage quotas, subscriptions, usage logs, cache accounting, and expression-based pricing for different usage tiers |
| Access control | Manage users, groups, fine-grained permissions, and API key restrictions; use OAuth/OIDC, passkeys, two-factor authentication, and login session management |
| Asynchronous tasks | Extend image, video, and other task APIs with JavaScript plugins, including task status and output retrieval; configure per-plugin concurrency, parked-call limits, and idle runtimes |
| Web console | Configure channels and models, inspect usage and audit logs, and try models in the playground; available in English, Simplified Chinese, Traditional Chinese, French, Japanese, Russian, and Vietnamese |

### Protocols and endpoints

| Interface | Common endpoints |
| --- | --- |
| OpenAI Chat / Responses | `POST /v1/chat/completions`, `POST /v1/responses` |
| Anthropic Messages | `POST /v1/messages` |
| Gemini | `POST /v1beta/models/{model}:generateContent`, `POST /v1beta/models/{model}:streamGenerateContent` |
| Realtime / Responses WebSocket | `GET /v1/realtime`, `GET /v1/responses` (WebSocket upgrade) |
| Images / audio | `/v1/images/generations`, `/v1/images/edits`, `/v1/audio/speech`, `/v1/audio/transcriptions`, `/v1/audio/translations` |
| Embeddings / rerank | `POST /v1/embeddings`, `POST /v1/rerank` |
| Task plugins | `POST /v1/tasks/{pluginKey}`, `GET /v1/tasks/{taskId}`, plus routes declared by each plugin |

[RelayKit](./relaykit/README.md) provides request, response, and streaming conversion between the four text protocols. Available features depend on the channel, upstream model, and conversion path; protocol-specific tools and fields may not map exactly. WebSocket support also requires a compatible upstream and channel configuration.

This README describes the current source tree. Check the release notes for the version you deploy.

<a id="quick-start"></a>

## Quick start

### Try locally with Docker

This starts a single instance with SQLite and binds it to localhost:

```bash
mkdir -p data
docker run --name new-api -d --restart unless-stopped \
  -p 127.0.0.1:3000:3000 \
  -e TZ=Asia/Shanghai \
  -v "$(pwd)/data:/data" \
  calciumion/new-api:latest
```

Open [http://localhost:3000](http://localhost:3000) and complete the setup wizard to create the administrator account. The `data` directory persists the SQLite database across container replacements.

### Make your first request

1. Add a channel with your upstream API key, available models, and group assignment; run a channel test.
2. Configure model pricing and ensure the user has quota or a valid subscription.
3. Create an API key in the console with access to the same group and models.
4. Set your client's base URL to `http://localhost:3000/v1` for OpenAI-compatible clients and use the **New API-issued key**.

Set `NEW_API_KEY` in your shell to that key. List the models accessible to it:

```bash
curl --fail-with-body http://localhost:3000/v1/models \
  -H "Authorization: Bearer ${NEW_API_KEY}"
```

Then call Responses, replacing `your-enabled-model` with an enabled model that supports this interface:

```bash
curl --fail-with-body http://localhost:3000/v1/responses \
  -H "Authorization: Bearer ${NEW_API_KEY}" \
  -H "Content-Type: application/json" \
  -d '{"model":"your-enabled-model","input":"Hello!"}'
```

<a id="deployment"></a>

## Deployment

### Docker Compose

The repository's [Compose configuration](./docker-compose.yml) starts **New API + PostgreSQL + Redis** by default. It also contains examples for MySQL and a separate ClickHouse log database.

```bash
git clone https://github.com/QuantumNous/new-api.git
cd new-api
```

Before starting, edit `docker-compose.yml`: replace the database and Redis example passwords in both the services and connection strings, and set a persistent random `SESSION_SECRET` (generate one with `openssl rand -hex 32`). For an HTTPS console, configure `SESSION_COOKIE_SECURE=true` and `SESSION_COOKIE_TRUSTED_URL` with its exact public HTTPS origin.

```bash
docker compose up -d
docker compose logs -f new-api
```

### Storage and configuration

| Component | Options |
| --- | --- |
| Main database | SQLite, MySQL ≥ 5.7.8, or PostgreSQL ≥ 9.6 |
| Separate log database | Configure with `LOG_SQL_DSN`; also supports ClickHouse |
| Cache | Optional Redis plus in-memory caching; use shared Redis when application nodes need shared rate limits |
| Container platforms | Linux amd64 / arm64 |

| Variable | Purpose |
| --- | --- |
| `SQL_DSN` | Main database connection; unset uses SQLite |
| `LOG_SQL_DSN` | Optional separate log database connection |
| `REDIS_CONN_STRING` | Redis connection string |
| `SESSION_SECRET` | Persistent authentication secret; all nodes must use the same value |
| `CRYPTO_SECRET` | Defaults to `SESSION_SECRET`; nodes sharing Redis must use the same effective value |
| `SESSION_COOKIE_SECURE` | Set to `true` for an HTTPS console; enables Secure refresh cookies and strict refresh/logout origin checks |
| `SESSION_COOKIE_TRUSTED_URL` | Required in Secure mode: comma-separated exact HTTPS origins, without paths or wildcards; leave unset for local HTTP |
| `TRUSTED_PROXIES` | Trusted reverse-proxy IPs/CIDRs, or `none`; explicitly configure for your network |

See the [environment example](./.env.example), [environment reference](https://docs.newapi.ai/en/docs/installation/config-maintenance/environment-variables), and [authentication and session guide](./docs/authentication.md) for full configuration. Configure container variables in Compose's `environment` or `env_file`; copying `.env.example` alone does not inject variables into the container.

For production, put the console behind HTTPS and configure your reverse proxy for streaming and WebSocket upgrades. Persist and back up the database and mounted data. Multi-node deployments must share the main database and authentication secrets; separate Redis instances or in-memory rate limiters count limits independently per node. The session guide describes propagation behavior for each topology.

Pin an image version from [Releases](https://github.com/QuantumNous/new-api/releases), review its upgrade notes, and back up before upgrading. The `latest` tag follows published builds and can change; migrations and compatibility must be assessed for your existing installation.

**Existing Compose deployments** need `stop_grace_period: 3m` under the `new-api` service in the local `docker-compose.yml`. Pulling a new image leaves this file unchanged. On the first upgrade, run `docker compose up -d --timeout 180 new-api` to give the old container up to three minutes to finish active requests and write pending batch updates to the database.

<a id="development"></a>

## Development and extensions

The backend uses Go and Gin. The web console uses React 19, TypeScript, Rsbuild, TanStack, and Tailwind CSS 4. Use Bun for frontend dependencies and scripts; see [go.mod](./go.mod) for the Go language baseline and [Dockerfile](./Dockerfile) for the container build toolchain.

Build the frontend before starting the backend, which embeds `web/dist`:

```bash
# Repository root
cd web
bun install --frozen-lockfile
bun run build
cd ..
go run .
```

In a second terminal, start the frontend development server:

```bash
cd web
bun run dev -- --port 5173
```

Open [http://localhost:5173](http://localhost:5173); the development server proxies API requests to the backend on port 3000. For a containerized development backend, see [docker-compose.dev.yml](./docker-compose.dev.yml) and the `make dev` target in [makefile](./makefile).

| Location | Responsibility |
| --- | --- |
| `router/`, `middleware/`, `controller/` | HTTP routes, access checks, and API handlers |
| `relay/` | Upstream adapters and request routing |
| `service/`, `model/` | Business logic and persistence |
| [relaykit/](./relaykit/README.md) | Independently buildable Go module for protocol DTOs and conversions |
| [plugins/tasks/](./plugins/tasks/) | JavaScript task plugins; see [Task Plugin API v1](./pluginkit/v1.md) for authoring and host boundaries |
| `web/` | Web console; see [frontend conventions](./web/AGENTS.md) |
| [electron/](./electron/README.md) | Desktop wrapper and packaging |

Read [AGENTS.md](./AGENTS.md) before contributing. Run checks appropriate to your change, including `make test` for the Go modules and `bun check -b`, `bun run lint`, `bun run test`, and `bun run build` in `web/` for frontend changes. Changes to RelayKit must also pass `GOWORK=off go build ./...` from `relaykit/`.

<a id="documentation"></a>

## Documentation and community

| Resource | Link |
| --- | --- |
| Official documentation | [Guides](https://docs.newapi.ai/en/docs) · [Installation](https://docs.newapi.ai/en/docs/installation) · [API reference](https://docs.newapi.ai/en/docs/api) |
| Project exploration | [DeepWiki](https://deepwiki.com/QuantumNous/new-api) |
| Questions and discussion | [FAQ](https://docs.newapi.ai/en/docs/support/faq) · [Community](https://docs.newapi.ai/en/docs/support/community-interaction) |
| Bugs and feature requests | [GitHub Issues](https://github.com/QuantumNous/new-api/issues) |
| Security reports | Follow the [security policy](./.github/SECURITY.md) for private reporting |

For bug reports, include the version, deployment method, reproduction steps, and redacted logs. Documentation, translations, provider integrations, and focused regression tests are all welcome contributions.

---

## 🔗 Related Projects

### Upstream Projects

| Project | Description |
|------|------|
| [One API](https://github.com/songquanpeng/one-api) | Original project base |
| [Midjourney-Proxy](https://github.com/novicezk/midjourney-proxy) | Midjourney interface support |

### Supporting Tools

| Project | Description |
|------|------|
| [new-api-key-tool](https://github.com/Calcium-Ion/new-api-key-tool) | Key quota query tool |
| [new-api-horizon](https://github.com/Calcium-Ion/new-api-horizon) | New API high-performance optimized version |

---

## 📜 License

This project is licensed under the [GNU Affero General Public License v3.0 (AGPLv3)](./LICENSE).

Additional terms under AGPLv3 Section 7 apply. Modified versions must preserve
the author attribution notice `Frontend design and development by New API
contributors.` in the appropriate legal notices and in any prominent about,
legal, footer, or attribution location presented by the user interface.

Modified versions that present a user interface must also preserve a visible
link to the original project: <https://github.com/QuantumNous/new-api>.

This is an open-source project developed based on [One API](https://github.com/songquanpeng/one-api) (MIT License).

If your organization's policies do not permit the use of AGPLv3-licensed software, or if you wish to avoid the open-source obligations of AGPLv3, please contact us at: [support@quantumnous.com](mailto:support@quantumnous.com)

See [NOTICE](./NOTICE) and [third-party licenses](./THIRD-PARTY-LICENSES.md) for attribution and dependency notices.

---

## 🌟 Star History

<div align="center">

[![Star History Chart](https://api.star-history.com/svg?repos=Calcium-Ion/new-api&type=Date)](https://star-history.com/#Calcium-Ion/new-api&Date)

</div>

---

<div align="center">

### 💖 Thank you for using New API

If this project is helpful to you, welcome to give us a ⭐️ Star！

**[Official Documentation](https://docs.newapi.ai/en/docs)** • **[Issue Feedback](https://github.com/Calcium-Ion/new-api/issues)** • **[Latest Release](https://github.com/Calcium-Ion/new-api/releases)**

<sub>Built with ❤️ by QuantumNous</sub>

</div>

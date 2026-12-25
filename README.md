<div align="center">

# NovaLink New API

<img src="./web/public/logo.png" alt="NovaLink New API" width="120" height="120" />

## NovaLink API 中转站

<!-- 在此替换中转站地址占位符。 -->
**访问中转站** <https://newapi.it120.cloud>

NovaLink 基于 [QuantumNous/new-api](https://github.com/QuantumNous/new-api) 二次开发，提供面向中转站的上游成本分析、用户运营、推广结算和站内文档管理。

[本仓库](https://github.com/zsz2018/NovaLink-new-api) · [NovaLink 版本发布](https://github.com/zsz2018/NovaLink-new-api/releases) · [问题反馈](https://github.com/zsz2018/NovaLink-new-api/issues) · [English](./README.en.md)

[上游监控与利润比较](#novalink-monitor) · [用户运营](#novalink-operations) · [返佣与提现](#novalink-referrals) · [站内文档](#novalink-docs) · [客服工单](#novalink-support) · [用户通知](#novalink-notifications) · [其他改进](#novalink-extras) · [使用入口](#novalink-entries) · [部署](#novalink-deployment) · [上游资料](#upstream-reference)

</div>

<a id="novalink-features"></a>

## NovaLink 新增功能

<a id="novalink-monitor"></a>

### 上游监控与模型利润比较

- **集中管理上游站点和账号**，维护币种、汇率及充值折算参数。服务端加密保存登录凭据，控制台可查看浏览器在线状态并撤销设备授权。
- **录制并执行浏览器采集流程**。配对独立的 NovaLink Browser Bridge 扩展后，在侧栏录制页面操作、配置字段映射并预览结果。控制台支持手动采集、按账号定时采集、人工验证后继续、取消、重试，以及查看任务诊断和历史快照。
- **从已授权登录的上游页面采集数据**，包括账号身份、余额、分组和倍率，以及可选的模型价格与充值记录。提供 New API、Sub2API 专用适配器及普通站点字段映射，支持分页、跨响应取值和嵌套分组模型列表。扩展向本站回传结构化结果，原始响应仅在当次任务的扩展内存中使用。
- **采集主备切换**。站点可配置一个备用地址。主站不可用时，正在执行的任务可切换一次，在备用站点重新认证并采集。重做已发出的非登录操作或非只读请求前，需管理员确认。采集快照会记录实际使用的站点。
- **按需使用 AI 辅助配置**普通站点的字段映射。管理员预览验证并确认保存后，后续采集直接执行已保存的规则。
- **从本地分组快捷绑定采购渠道**，可选择上游账号及分组、查看已采集的分组倍率、批量绑定本地模型或指定单个模型的对应关系，并可筛选渠道成本绑定。
- **同步渠道模型与可用状态**。支持同步完整模型目录，或只同步白名单中经渠道接口确认可用的模型。普通站点可单独配置并验证模型目录。对绑定到 New API 的渠道，经验证上游分组不可用时可自动暂停，分组恢复且渠道探测通过后可恢复。
- **管理监控历史**。采集任务、快照与模型同步记录支持分页查看，模型同步历史可配置自动清理。
- **在同一用量场景中比较售价和采购成本**，可调整输入、输出、缓存读写 Token 和请求次数。支持按 Token、按次、阶梯价格及受支持的原生计费表达式，纳入汇率、分组倍率、充值折算及双方费率设置。可筛选亏损线路，查看毛利、毛利率、成本数据覆盖率，以及按阶梯和计费项拆分的明细。
- **在采购报价缺失时选用官方参考价估算**。管理员可按账号启用并审核模型与分组的价格映射。估算只在成本比较中使用，并标注价格来源。已采集的价格优先，待核实或暂不支持的报价单独标明。
- **按本站分组启用自动调价**。在「模型与预估利润」旁打开「分组自动调价」，设置该组的模型最低利润率。系统沿用当前用量场景和「计入运营成本」选项，逐一校验分组内所有启用渠道的模型及其展示档位。利润率低于门槛时上调分组倍率。经核实的上游降价使所需倍率下降时，可按比例下调，同时守住最低利润率。
- **核验价格并复查调价记录**。所需价格缺失、无法核验，或只能使用官方参考价估算时，系统阻止调价。管理员可在右侧抽屉展开或收起价格核验明细，并查看调价记录中的调整前后倍率、利润率、影响决策的档位及关联采集快照。
- **发布批次变动公告**。每批上游监控将实际生效的调价和模型启停合并为一条站内公告，按本站分组列出倍率变化、受影响的模型及启用和停用清单。模型失去最后一条可用渠道时记为停用，恢复可用时记为启用。公告沿用现有的显示开关，管理员也可编辑自动公告并恢复原文。

> 上游监控和浏览器扩展仍在本地开发。启用采集需部署匹配的扩展、配置 `UPSTREAM_MONITOR_KEY` 并由超级管理员完成设备配对。

<a id="novalink-operations"></a>

### 用户运营与贡献等级

- **运营报表**支持预设及自定义时间范围，可查看用户活跃、钱包余额与欠费、注册转化、首购复购、消费与邀请排行。已核验收款按支付服务商、方式和原币种展示。每日收入表将符合条件的收款和按原兑换日统计的兑换码面值换算为人民币，并标出统计缺口。
- **用量留存与采集状态**展示注册后第 1、7、30 日的付费用量留存。留存率以目标日期已结束且用量记录完整的用户为分母。后台可检查统计采集的运行状态及历史覆盖情况。
- **加权年度贡献等级**按已核验外部钱包充值的净本金计算。本人充值计入本人贡献的权重为 100%，直属受邀用户的充值计入邀请人贡献的权重为 50%。单笔贡献自入账起保留 365 天，每年北京时间 1 月 1 日复评，年内达到门槛可升级。等级可配置贡献门槛、返佣比例和释放延迟，钱包显示当前等级、贡献明细、升级进度和变更历史。
- **充值码与赠送码**分别管理。符合条件的充值码兑换可计入贡献等级和首购资格；赠送码只增加钱包额度，不计入购买统计或首购资格。
- **首购与首次订阅礼包**可分别配置固定赠额或比例、最低购买额、奖励上限和发放延迟。钱包充值与符合条件的兑换码共用一次终身首购资格，首次订阅单独计算。注册赠送及邀请赠送沿用即时发放，邀请双方的金额可分别配置。用户可查看发放进度，超级管理员可暂停、恢复、取消或重试尚未发放的奖励。
- **用户和收益管理**支持查看个人贡献、奖励及推广收益记录。超级管理员可指定等级、恢复自动等级或单独暂停收益。用户列表支持批量启用、禁用、增加额度，用户列表和管理端用量日志均可按用户 ID 精确查询。
- **运营净利润估算**可在利润对比中启用。根据最近 30 个完整北京时间自然日的合格收款、额度面值、已发放奖励、已释放返佣和支付手续费，估算场景净利润。待发奖励、待释放返佣和数据缺口单独列示。

<a id="novalink-referrals"></a>

### 推广返佣与提现

| 推广模式 | 收益计算依据 |
| --- | --- |
| 关闭 | 暂停新增收益。 |
| 充值返佣 | 直属受邀用户的合格钱包充值入账后计算返佣。 |
| 消费返佣 | 直属受邀用户实际消耗合格的已核验充值额度后计算返佣。 |

- **推广收益独立记账**。每笔合格充值保留当时的推广关系、政策、等级、比例和释放延迟，触发升级的充值沿用升级前的比例。用户可查看待释放、可用和冻结余额，查询历史佣金、受邀用户充值批次及提现状态。
- **推广模式切换**支持预览受影响的充值批次和待结算金额。从消费返佣切换至充值返佣时，超级管理员确认后按原条款结算尚未消费的合格本金，受邀用户的消费钱包余额照常使用。待切换结算完成后，可再次启用消费返佣。
- **划转与人工提现**共用可用推广余额。用户可将余额划入消费钱包，或按站点设置的金额范围申请提现。申请会锁定人民币报价和对应余额，由超级管理员认领、人工付款并登记流水。用户可取消尚未认领的申请。

> 加权贡献等级需由超级管理员发布已启用的多等级政策。新增返佣、首购礼包、首次订阅礼包和提现默认关闭，可在用户运营中配置。

<a id="novalink-docs"></a>

### 站内文档中心

- **公开阅读与搜索**。访客可从站点导航进入 `/docs`，按分组浏览已发布的 Markdown 文章，也可按标题或分组搜索并直接打开结果。可在同一阅读页切换文章。阅读页支持移动端目录、正文标题导航、复制章节链接及代码片段。
- **目录与文章管理**。在站点与品牌设置中维护文档分组、文章归属和展示顺序。编辑工作区提供实时预览、全页预览、保存草稿、发布和下架。
- **草稿与发布快照分别保存**。保存草稿后，读者仍可访问上次发布的版本。首次发布后文章地址固定，目录调整可以单独保存。

<a id="novalink-support"></a>

### 客服工单与举报

- **我的工单**支持提交 API 错误、账号、支付、功能建议和举报等问题。提交 API 错误时可直接输入请求 ID，也可搜索并选择请求记录。用户可在工单内查看进度并继续回复。
- **工单管理**支持按分类和状态筛选、回复、标记完成、关闭和重新打开。侧栏提醒显示待回复工单，用户也会收到工单完成提醒。

<a id="novalink-notifications"></a>

### 用户通知与余额提醒

- 在「个人设置 → 通知方式」为余额不足提醒设置个人阈值，并选择一个接收渠道。低于阈值时提醒一次，余额恢复后再次低于阈值才会再提醒。管理员已启用的通知也使用所选渠道。
- 除邮箱、通用 Webhook、Bark 和 Gotify 外，还支持企业微信、飞书、Telegram、钉钉、Slack、Discord、ntfy 和 Pushover。
- 八个新增渠道保存后可发送测试通知，不包含真实余额，也不占用正式提醒次数。凭据加密保存，页面不回显。当前源码复用现有 `CRYPTO_SECRET`，未配置时沿用 `SESSION_SECRET`，无需新增部署变量。

<a id="novalink-extras"></a>

### 客户端接入与维护改进

- **API 密钥导入快捷按钮**支持从聊天预设中设置图标并勾选最多 3 项，按预设顺序直接显示在密钥列表。其余预设仍可从菜单打开。设置支持可视化编辑和 JSON 编辑。
- **一键导入 CC Switch**。从 API 密钥列表选择 Claude Code、Codex、Gemini CLI 等应用，填写配置名称并按需选择模型，再打开 CC Switch 确认导入。需要 CC Switch v4.0.47 或更新版本。
- **API 密钥预算与涨价保护**。可为密钥设置定期重置额度，例如为每位员工分配独立密钥和周期预算；也可启用分组涨价暂停，避免密钥在涨价后继续使用该分组。
- **创建密钥后复制 API 地址**。成功创建后可从下拉列表切换并复制所需的 API 地址。
- **一键导入 AstrLink**。可从 API 密钥列表打开 AstrLink 并预填接入配置。
- **火山引擎模型获取**。新建或编辑火山引擎渠道时，可从上游获取模型列表并选择要启用的模型。
- **API 密钥分组描述**在候选列表和选中后均可完整显示，保留多行说明并自动换行。
- **NovaLink 版本检查**让管理员从控制台顶部查看当前版本、检查本分支发布并打开发布说明。普通登录用户在此位置可打开本分支仓库，错误页面也提供本分支的问题反馈入口。
- **NovaLink 图标**应用于 Web 标志、浏览器标签和 Electron 桌面应用与托盘。
- **Gemini 混合输出计费修复**在候选用量缺失时合并文本与 PCM 音频的用量估算，并保留上游已报告的思考用量。
- **钱包和任务结算恢复**支持同步钱包结算重试和离线挂账核对。异步任务和 Midjourney 的令牌缓存更新支持持久化重试。已保存结算意图的即时图片可在暂时结算失败时返回结果。

<a id="novalink-entries"></a>

### 使用入口

| 功能 | 入口 | 使用角色 |
| --- | --- | --- |
| 上游采集、配置与利润对比 | 上游监控 · `/upstream-monitor` | 超级管理员 |
| 用户运营、奖励记录与提现处理 | 用户管理 → 运营概览 · `/users` | 管理员查看获授权的数据，超级管理员可配置和处理提现 |
| 等级进度、推广佣金和提现申请 | 钱包 → 推荐计划 · `/wallet` | 登录用户 |
| 搜索和阅读已发布的文档 | 站点文档 · `/docs` | 访客与登录用户 |
| 编辑和发布文档 | 站点与品牌 → 站点文档 · `/system-settings/site/docs` | 超级管理员 |
| 提交工单或举报、查看回复 | 我的工单 · `/support-tickets` | 登录用户 |
| 筛选和处理工单 | 工单管理 · `/admin/support-tickets` | 管理员 |
| 配置余额提醒与测试通知 | 个人设置 → 通知方式 · `/profile` | 登录用户 |
| 配置密钥导入快捷按钮 | 系统设置 → 内容 → 聊天预设 · `/system-settings/content/chat` | 超级管理员 |
| 导入 CC Switch 或使用聊天预设 | API 密钥 · `/keys` | 登录用户 |

<a id="novalink-deployment"></a>

### 部署 NovaLink

使用 [NovaLink 发布页](https://github.com/zsz2018/NovaLink-new-api/releases)中与部署平台匹配的产物，或从本仓库源码构建。使用 Docker 可在仓库根目录执行 `docker build -t novalink-new-api:local .`，然后将 [Compose 配置](./docker-compose.yml) 中 `new-api` 服务的 `image` 改为该本地镜像。下方上游快速开始中的 `calciumion/new-api:latest` 提供 New API 的上游功能。

#### 部署时需要保留的配置

首次部署可从 [.env.example](./.env.example) 复制一份部署用 `.env`。已有部署在原文件中逐项补齐，升级、恢复或迁移时带上原有配置。仓库的 [正式 Compose 模板](./docker-compose.yml) 和 [开发 Compose 模板](./docker-compose.dev.yml) 都会从 `.env` 向应用容器传入下表的四个密钥。自建 Compose 文件也需要在 `environment` 中显式映射所用变量。若终端中已导出同名变量，Compose 会优先使用终端里的值。

| 密钥 | 什么时候需要 | 重启、升级与多节点 |
| --- | --- | --- |
| `SESSION_SECRET` | 生产环境单节点和多节点都应设置。首次可用 `openssl rand -hex 32` 生成 | 所有节点使用同一个值。留空时每次启动生成临时值，改值会使现有登录和临时鉴权凭证失效 |
| `CRYPTO_SECRET` | 可留空，程序默认沿用 `SESSION_SECRET`。已有单独配置时保留原值 | 共用 Redis、共同处理任务附件或用户通知的节点使用相同的有效值。变更会使旧缓存摘要和已签发的任务附件链接失效，也会影响已保存通知凭据的解密 |
| `UPSTREAM_MONITOR_KEY` | 启用上游监控时配置，用于加密站点凭据。首次运行 `openssl rand -base64 32` | 继续使用同一批凭据的实例必须沿用原值，否则无法解密 |
| `PAYMENT_CREDENTIAL_KEY` | 使用任一支付网关（含支付宝 AI付沙箱）时配置，用于加密当前及历史支付凭据。首次另行运行 `openssl rand -base64 32` | 继续使用同一数据库的节点沿用原值。丢失或替换会影响收款、历史订单查单和回调 |

两个功能密钥各自独立生成，保留完整 Base64 输出和末尾的 `=`。密钥与数据库分别备份，部署用 `.env` 保存在受限位置。

| 部署配置 | 怎么填和怎么保留 |
| --- | --- |
| `SQL_DSN`、`SQLITE_PATH`、`LOG_SQL_DSN` | 保留主库连接和数据卷。未设 `SQL_DSN` 时使用 SQLite，保留原 SQLite 数据文件和路径。配置了独立日志库时单独备份该库。多个应用节点共用同一个主数据库 |
| `REDIS_CONN_STRING` | 使用 Redis 时保存原连接配置。Compose 内置 Redis 的密码要与连接串一致。共享 Redis 的节点应指向同一实例和逻辑库 |
| 内置数据库和 Redis 的密码 | 首次正式部署时替换 Compose 中的示例密码，并同步修改 `SQL_DSN` 和 `REDIS_CONN_STRING`。已有数据库要先在数据库中更新账号密码，再同步连接配置。改 `POSTGRES_PASSWORD` 或 `MYSQL_ROOT_PASSWORD` 环境变量不会替已初始化的数据库改密码 |
| `SESSION_COOKIE_SECURE`、`SESSION_COOKIE_TRUSTED_URL` | 公网 HTTPS 控制台使用 `true`，并填实际浏览器访问的精确 HTTPS Origin，多个地址用英文逗号分隔。本地 HTTP 用 `false`，可信源留空。开发模板默认使用本地 HTTP |
| `TRUSTED_PROXIES` | 按实际网络填写可信反向代理 IP/CIDR，直连可设 `none`。迁移后代理地址变化时更新 |
| `NODE_TYPE`、`NODE_NAME` | 单节点用 `master`。多节点保留一个 `master` 负责迁移与主节点任务，其余设置 `slave`。`NODE_NAME` 为审计名称，每个节点使用独立且稳定的名称 |

正式模板从 `.env` 注入会话 HTTPS、可信代理和节点相关变量。数据库与 Redis 连接则按模板现有写法在对应服务的配置及应用 `environment` 中同步设置。更改环境变量后需重建应用容器。升级前备份数据库和持久化挂载，先停止旧版钱包及支付写入实例。支付网关的商户配置和站点「服务器地址」在管理后台保存，迁移时随数据库恢复；域名变更后更新站点地址和反向代理配置。

#### Docker 部署支付宝 AI付

1. **使用包含统一支付凭据功能的 NovaLink 镜像。** 在源码根目录执行 `docker build -t novalink-new-api:local .`。将 [docker-compose.yml](./docker-compose.yml) 中 `services.new-api.image` 的上游镜像 `calciumion/new-api:latest` 改为该镜像。也可以填写同版本的自有镜像名。
2. **在 Compose 文件同目录的 `.env` 配置密钥。** 首次生成统一支付密钥时运行 `openssl rand -base64 32`，把完整输出填到 `PAYMENT_CREDENTIAL_KEY=` 后，保留末尾的 `=`。已经使用统一密钥的部署沿用原值。站点没有支付凭据或历史支付凭据时可以留空。已有 v1.11.0 支付配置的部署按下方步骤迁移。
3. **确认 Compose 将变量传给容器。** 仓库的正式和开发 Compose 模板都已配置映射。如果使用自建 Compose 文件，在 `services.new-api.environment` **现有列表内**加上这一行，不要新建第二个 `environment`。宿主机 `.env` 只提供 Compose 的变量替换，缺少映射时不会自动传进容器。

   ```yaml
   - "PAYMENT_CREDENTIAL_KEY=${PAYMENT_CREDENTIAL_KEY:-}"
   ```

4. **应用配置。** 在部署目录执行 `docker compose --env-file .env config -q` 检查配置。从旧版升级时先备份数据库，停止仍在处理付款和钱包写入的旧版实例。首次启动执行 `docker compose --env-file .env up -d`；数据库和 Redis 已运行、只需更新应用容器时执行 `docker compose --env-file .env up -d --no-deps --force-recreate new-api`。单独执行 `docker compose restart new-api` 不会重新读取环境变量。不需要删除数据库卷。
5. **在管理后台配置并验证。** 打开「系统设置 → 计费与支付 → 支付网关 → 支付宝（AI付）」，确认未再提示缺少密钥，然后添加商户。正式收款需确认支付合规，将站点的「服务器地址」设置为公网 HTTPS 地址，让反向代理把 `/api/alipay-direct/notify` 转发到应用，并配置已开通对应产品的生产商户后再开启网关。站内二维码需要当面付权限；不支持时可跳转到支付宝收银台。沙箱可用 [docker-compose.dev.yml](./docker-compose.dev.yml) 进行本地测试，无公网 HTTPS 时可通过查单确认，不会增加正式钱包余额或套餐权益。

**升级和迁移**

- 所有共用数据库的节点使用同一个持久的 `PAYMENT_CREDENTIAL_KEY`。密钥与数据库分别备份。
- 升级已有部署时先停止旧实例，备份数据库，并配置 `PAYMENT_CREDENTIAL_KEY`。主节点启动时会加密旧版网关保存的支付凭据，主节点启动成功后再启动从节点。
- 升级后，易支付、Stripe、Creem、Waffo 和 Waffo Pancake 默认暂停接新单。新订单绑定创建时的凭据版本。旧版订单沿用升级时保留的可用验证配置，旧版从未记录的更早凭据版本无法恢复。在后台核对配置并显式启用需要的网关。修改收款配置会再次暂停接新单。

订单超过「自动查单延迟」仍待支付时，后台会向支付宝查询，默认延迟 5 分钟。管理员也可在「支付宝订单」按站内订单号或支付宝交易号主动查单。用尚未同步的支付宝交易号查询时，需选中该笔交易的商户。订单列表显示首次确认支付的来源（验签回调或验签查单）。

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
  </a><!--
  --><a href="https://github.com/Calcium-Ion/new-api/releases/latest">
    <img src="https://img.shields.io/github/v/release/Calcium-Ion/new-api?color=brightgreen&include_prereleases" alt="release">
  </a><!--
  --><a href="https://hub.docker.com/r/CalciumIon/new-api">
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
  </a><!--
  -->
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
  </a><!--
  --><a href="https://github.com/iOfficeAI/AionUi/" target="_blank">
    <img src="./docs/images/aionui.png" alt="Aion UI" height="80" />
  </a><!--
  --><a href="https://bda.pku.edu.cn/" target="_blank">
    <img src="./docs/images/pku.png" alt="Peking University" height="80" />
  </a><!--
  --><a href="https://www.aliyun.com/" target="_blank">
    <img src="./docs/images/aliyun.png" alt="Alibaba Cloud" height="80" />
  </a><!--
  --><a href="https://io.net/" target="_blank">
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

Before starting, edit the Compose file to replace the database and Redis example passwords in both the service settings and the connection strings. Set a persistent `SESSION_SECRET` in `.env` using a value generated by `openssl rand -hex 32`. For an HTTPS console, set `SESSION_COOKIE_SECURE=true` and set `SESSION_COOKIE_TRUSTED_URL` to the exact public HTTPS origin in the same `.env`. The repository's Compose template passes these values to the application container.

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

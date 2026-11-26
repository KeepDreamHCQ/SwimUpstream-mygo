# aData

macOS A 股与港股行情工具。行情与主要分析数据优先走 FinShare，获取不到时自动回退到长桥 OpenAPI 和 AData。桌面窗口使用 MyGo 原生 UI。 [MyGo](https://github.com/egoist/mygo) · [FinShare](https://github.com/finvfamily/finshare) · [长桥 Go SDK](https://github.com/longbridge/openapi-go) · [AData](https://github.com/1nchaos/adata)

页面和控件遵循 [aData 全局 UI 规范](docs/UI_GUIDELINES.md)。

## 启动

在项目目录用 Go 1.27.4 和 uv 执行以下命令。uv 会用 Python 3.12 创建项目的 `.venv`。

```sh
uv sync --locked
go tool mygo dev
```

## 配置长桥免费行情

在长桥开发者中心开通 OpenAPI，获取用于行情查询的 App Key、App Secret 和 Access Token。在 `~/Library/Application Support/aData/longbridge.toml` 填写以下配置，设为仅当前用户可读，然后重启 aData。终端启动也支持 `LONGBRIDGE_APP_KEY`、`LONGBRIDGE_APP_SECRET`、`LONGBRIDGE_ACCESS_TOKEN` 环境变量。 [开通说明](https://open.longbridge.com/zh-CN/docs)

```toml
[longbridge]
app_key = "你的 App Key"
app_secret = "你的 App Secret"
access_token = "你的 Access Token"
```

「设置」显示长桥配置状态。港股可按代码进入详情（如 `00700.HK` 或 `00700`）。实时报价、分时和 K 线优先从 FinShare 读取，不可用时回退到长桥 OpenAPI（A 股和 ETF 再回退到 AData）。长桥还提供港股简称搜索、交易币种、港股交易日历和财报；交易币种确认后可加自选、设置提醒和录入成交。

A 股支持六位代码和带交易所后缀的写法，分析页提供板块、资金、龙虎榜、热度和财务摘要（资金、龙虎榜和财务摘要优先走 FinShare，失败时回退到 AData；板块、热度和交易日历由 AData 提供）。股票搜索先使用本地名单和最近一次在线更新，并在缓存过期时后台通过 FinShare 补充新股和简称。

FinShare 与长桥均无法获取 A 股或 ETF 的日、周、月 K 线时，回退到 AData（东方财富与同花顺）的对应周期与复权行情。日 K 可补充当日开盘价、成交量和成交额。股票详情将 K 线、分时、板块、资金、龙虎榜、热度、财报与港股币种缓存在 `~/Library/Application Support/aData/stock-details/`（最多保留最近 64 只股票），最新价、单日最高和单日最低每次实时获取。

在股票详情可加自选，或设置「涨到」「跌到」价格提醒与「较今开涨」「较今开跌」百分比提醒。自选、阈值和触发记录保存在 `~/Library/Application Support/aData/watch.json`。aData 运行时，每分钟检查连续交易时段内的报价，只接受两分钟内的成交价格；触发后发送带「我知道了」按钮的系统通知，未点击「我知道了」时每两分钟重新发送，直到确认或调整规则。港股提醒使用港交所交易日历，并需要账号的 OpenAPI 实时行情权限。每条规则触发一次，可在「提醒」面板重新启用。 [长桥行情权限](https://open.longbridge.com/zh-CN/docs/quote/overview)

在「持仓」中录入股票或场内 ETF 成交。港股按交易币种记账，多币种持仓可切换查看对应的市值和盈亏。成交记录保存在 `~/Library/Application Support/aData/trades.json`。持仓成本采用移动平均法，买入手续费计入成本，当日盈亏同时计入当日买卖和手续费。

在右上角「设置」中填写服务费率。也可选择 PDF、PNG 或 JPG 交割单，在本机识别券商佣金费率，核对后保存。费率保存在 `~/Library/Application Support/aData/settings.json`。新增成交按成交金额和费率自动计费，金额四舍五入到分。

进入持仓页、保存成交或点击「刷新」会查询分时行情。旧报价带有时间戳，缺少计算所需行情的金额显示为 `—`。

点击 macOS 菜单栏的 aData 图标可查看市值、盈亏、持仓和自选行情。持仓和自选的展开状态保存在 `~/Library/Application Support/aData/menu_bar.json`。关闭主窗口后，可从面板或 Dock 重新打开主窗口。按 ⌘Q 退出应用。

## 验证与构建

```sh
go test ./...
.venv/bin/python -I internal/market/bridge.py series 601288 2026-01-05 2026-01-09 1 1
go tool mygo build -skip-dmg
```

本机 `.app` 位于 `build/` 的平台目录内，从那里打开时会使用项目的 `.venv` 调用 AData 和 FinShare。

项目使用兼容 Apple Silicon 的 `mini-racer`，并在子进程中为 AData 2.9.5 保留旧的模块导入名。 [mini-racer 安装包](https://pypi.org/project/mini-racer/0.14.1/)

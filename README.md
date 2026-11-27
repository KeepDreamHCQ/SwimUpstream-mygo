# SwimUpstream

macOS A 股与港股行情工具，支持沪深京 A 股及场内 ETF。A 股报价来自新浪财经，港股报价、两地分时和简称搜索来自腾讯行情。桌面窗口使用 MyGo 原生 UI。 [MyGo](https://github.com/egoist/mygo) · [Stockbar 数据来源参考](https://github.com/VGEAREN/Stockbar/blob/v1.4.0/README_CN.md#L93-L106)

页面和控件遵循 [SwimUpstream 全局 UI 规范](docs/UI_GUIDELINES.md)。

## 启动

在项目目录用 Go 1.27.4 和 uv 执行以下命令。uv 会用 Python 3.12 创建项目的 `.venv`。

```sh
uv sync --locked
go tool mygo dev
```

## 数据源与可选配置

港股可按简称、`00700.HK` 或 `00700` 搜索，交易币种由腾讯报价确认。查报价、查分时、搜索和录入成交可以直接使用。在线搜索不可用时，可通过本地名单、持仓和自选找到已有证券。

日、周、月 K 线优先用腾讯，年 K 由月 K 聚合。腾讯缺少所选复权周期或有效历史时，依次尝试 FinShare、长桥 OpenAPI 和 AData，港股使用前两级。五日及分钟周期从原有 5 分钟 K 线渠道读取历史。 [FinShare](https://github.com/finvfamily/finshare) · [长桥 Go SDK](https://github.com/longbridge/openapi-go) · [AData](https://github.com/1nchaos/adata)

在长桥开发者中心开通 OpenAPI，获取用于行情查询的 App Key、App Secret 和 Access Token。在 `~/Library/Application Support/SwimUpstream/longbridge.toml` 填写以下配置，设为仅当前用户可读，然后重启 SwimUpstream。终端启动也支持 `LONGBRIDGE_APP_KEY`、`LONGBRIDGE_APP_SECRET`、`LONGBRIDGE_ACCESS_TOKEN` 环境变量。 [开通说明](https://open.longbridge.com/zh-CN/docs)

```toml
[longbridge]
app_key = "你的 App Key"
app_secret = "你的 App Secret"
access_token = "你的 Access Token"
```

「设置」显示长桥配置状态。长桥用于港股交易日历、财报和部分 K 线回退。

A 股支持六位代码和带交易所后缀的写法。资金、龙虎榜和财务摘要优先用 FinShare，失败时用 AData。板块、热度和 A 股交易日历由 AData 提供。

股票详情与热度排名将 K 线、分时、板块、资金、龙虎榜、热度、财报与港股币种缓存在 `~/Library/Application Support/SwimUpstream/stock-details/`（最多保留最近 64 只股票）。每次刷新报价都会重新查询最新价、单日最高和单日最低。

在股票详情可加自选，或设置「涨到」「跌到」价格提醒与「较今开涨」「较今开跌」百分比提醒。自选、阈值和触发记录保存在 `~/Library/Application Support/SwimUpstream/watch.json`。SwimUpstream 运行时，每分钟检查当前交易时段内的报价，只接受两分钟内的成交价格。触发后发送带「我知道了」按钮的系统通知，每两分钟重新发送，直到确认或调整规则。港股提醒通过长桥交易日历核对休市和半日市。每条规则触发一次，可在「提醒」面板重新启用。

在「持仓」中录入股票或场内 ETF 成交。港股按交易币种记账，多币种持仓可切换查看对应的市值和盈亏。成交记录保存在 `~/Library/Application Support/SwimUpstream/trades.json`。持仓成本采用移动平均法，买入手续费计入成本，当日盈亏同时计入当日买卖和手续费。

在右上角「设置」中填写服务费率。也可选择 PDF、PNG 或 JPG 交割单，在本机识别券商佣金费率，核对后保存。费率保存在 `~/Library/Application Support/SwimUpstream/settings.json`。新增成交按成交金额和费率自动计费，金额四舍五入到分。

进入持仓页、保存成交或点击「刷新」会查询分时行情。旧报价带有时间戳，缺少计算所需行情的金额显示为 `—`。

点击 macOS 菜单栏的 SwimUpstream 图标可查看市值、盈亏、持仓和自选行情。持仓和自选的展开状态保存在 `~/Library/Application Support/SwimUpstream/menu_bar.json`。关闭主窗口后，可从面板或 Dock 重新打开主窗口。按 ⌘Q 退出应用。

## 验证与构建

```sh
go test ./...
.venv/bin/python -I internal/market/bridge.py series 601288 2026-01-05 2026-01-09 1 1
go tool mygo build -skip-dmg
```

本机 `.app` 位于 `build/` 的平台目录内，从那里打开时会使用项目的 `.venv` 调用 AData 和 FinShare。

项目使用兼容 Apple Silicon 的 `mini-racer`，并在子进程中为 AData 2.9.5 保留旧的模块导入名。 [mini-racer 安装包](https://pypi.org/project/mini-racer/0.14.1/)

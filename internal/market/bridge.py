import argparse
import csv
import json
import math
import os
import re
import sys
import time
from contextlib import redirect_stdout
from datetime import date, datetime, timedelta, timezone
from decimal import Decimal, DecimalException, ROUND_HALF_UP
from functools import partial
from html import unescape

BEIJING = timezone(timedelta(hours=8))
EM_HEADERS = {"Referer": "https://quote.eastmoney.com/", "User-Agent": "Mozilla/5.0"}


def stock_code(value):
    if not re.fullmatch(r"[0-9]{6}", value):
        raise argparse.ArgumentTypeError("请输入 6 位数字股票代码")
    return value


def hk_code(value):
    if not re.fullmatch(r"[0-9]{5}\.HK", value) or value == "00000.HK":
        raise argparse.ArgumentTypeError("请输入有效港股代码（如 00700.HK）")
    return value


def security_code(value):
    if re.fullmatch(r"[0-9]{6}", value):
        return value
    if re.fullmatch(r"[0-9]{5}\.HK", value) and value != "00000.HK":
        return value
    raise argparse.ArgumentTypeError("请输入 6 位数字代码或港股代码（如 00700.HK）")


def finshare_security(code):
    if code.endswith(".HK"):
        return code, code[:5], 116, 1.0, True, False
    if code.startswith(("60", "68", "5")):
        return f"{code}.SH", code, 1, 100.0, False, code[:2] in ("60", "68")
    if code[:2] in ("43", "83", "87", "92"):
        return f"{code}.BJ", code, 0, 100.0, False, False
    return f"{code}.SZ", code, 0, 100.0, False, code[:2] in ("00", "30")


def configure_finshare():
    from finshare.config.settings import config

    config.data_source.timeout = 3
    config.data_source.request_timeout = 3
    config.data_source.retry_times = 1
    config.data_source.request_interval = 0


def _is_future_same_day(at):
    now = datetime.now(BEIJING)
    return at.date() == now.date() and at - now > timedelta(minutes=2)


def number(value):
    try:
        value = float(value)
    except (ValueError, TypeError, OverflowError):
        return None
    return value if math.isfinite(value) else None


def price_units(value):
    try:
        amount = Decimal(str(value))
    except DecimalException:
        return 0
    if not amount.is_finite() or not 0 < amount < Decimal(2**63) / 10_000:
        return 0
    units = int((amount * 10_000).to_integral_value(rounding=ROUND_HALF_UP))
    return units if units < 2**63 else 0


def scaled_price_units(value, decimals):
    try:
        raw = Decimal(str(value))
    except DecimalException:
        return 0
    if not raw.is_finite() or raw <= 0:
        return 0
    return price_units(raw / (Decimal(10) ** decimals))


def _eastmoney_source(*, expected_code=None, expected_market=None, klt=None):
    configure_finshare()
    from finshare.sources.eastmoney_source import EastMoneyDataSource

    class Source(EastMoneyDataSource):
        def __init__(self):
            super().__init__()
            self.request_interval = 0
            self.last_response = None
            self.failed = False
            self.etf_total = None

        # Each bridge invocation is short-lived; do not let one host's error silence a different endpoint.
        def is_in_cooldown(self):
            return False

        def _make_request(self, url, params=None, headers=None):
            if params is not None:
                params = dict(params)
                if klt is not None and "klt" in params:
                    params["klt"] = klt
            req_headers = {**EM_HEADERS, **(headers or {})}
            response = super()._make_request(url, params, req_headers)
            if response is None:
                self.failed = True
                return None
            data = response.get("data") if isinstance(response, dict) else None
            if expected_code is not None and isinstance(data, dict):
                got_code = data.get("code") or data.get("f57")
                got_market = data.get("market")
                if (got_code is not None and str(got_code) != expected_code) or (
                    expected_market is not None and got_market is not None and got_market != expected_market
                ):
                    raise ValueError("东财返回的证券与请求代码不一致")
            if isinstance(data, dict) and isinstance(data.get("total"), int):
                self.etf_total = data["total"]
            self.last_response = response
            return response

    return Source()


def _sina_source():
    configure_finshare()
    from finshare.sources.sina_source import SinaDataSource

    class Source(SinaDataSource):
        def __init__(self):
            super().__init__()
            self.request_interval = 0
            self.last_text = ""

        # FinShare's Sina parser strips market prefixes without removing '.'; keep prefix form so codes match.
        def _ensure_full_code(self, code):
            full = super()._ensure_full_code(code)
            if "." in full:
                num, market = full.split(".", 1)
                return f"{market}{num}"
            return full

        def _make_request(self, url, params=None, headers=None):
            text = super()._make_request(url, params, headers)
            self.last_text = text or ""
            return text

    return Source()


def _parse_em_klines(klines, *, start, end, adjust, share_factor):
    bars = {}
    for line in klines:
        parts = str(line).split(",")
        if len(parts) < 6:
            continue
        raw_time = parts[0].strip()
        at = None
        for fmt in ("%Y-%m-%d %H:%M:%S", "%Y-%m-%d %H:%M", "%Y-%m-%d"):
            try:
                at = datetime.strptime(raw_time, fmt).replace(tzinfo=BEIJING)
                break
            except ValueError:
                continue
        if at is None or not start <= at.date() <= end:
            continue
        opened, closed, high, low = map(number, parts[1:5])
        if None in (opened, closed, high, low) or not low <= min(opened, closed) <= max(opened, closed) <= high:
            continue
        if adjust == 0 and low <= 0:
            continue
        volume = number(parts[5])
        volume = volume * share_factor if volume is not None and volume >= 0 else None
        amount = number(parts[6]) if len(parts) > 6 else None
        if amount is not None and amount < 0:
            amount = None
        pre_close = None
        if len(parts) > 9:
            change = number(parts[9])
            if change is not None:
                candidate = round(closed - change, 4)
                if adjust != 0 or candidate > 0:
                    pre_close = candidate
        turnover = number(parts[10]) if len(parts) > 10 else None
        if turnover is not None and turnover < 0:
            turnover = None
        bars[at] = {
            "at": at.isoformat(timespec="seconds"),
            "open": opened,
            "high": high,
            "low": low,
            "close": closed,
            "volume": volume,
            "amount": amount,
            "pre_close": pre_close,
            "turnover_ratio": turnover,
        }
    return bars


def _parse_history_rows(rows, *, expected_code, start, end, adjust, share_factor, keep_turnover, keep_amount):
    bars = {}
    for row in rows:
        day = getattr(row, "trade_date", None)
        row_code = getattr(row, "code", "")
        if row_code != expected_code or type(day) is not date or not start <= day <= end:
            continue
        opened, high, low, closed = map(
            number, (row.open_price, row.high_price, row.low_price, row.close_price),
        )
        if None in (opened, high, low, closed) or not low <= min(opened, closed) <= max(opened, closed) <= high:
            continue
        if adjust == 0 and low <= 0:
            continue
        volume = number(getattr(row, "volume", None))
        volume = volume * share_factor if volume is not None and volume >= 0 else None
        amount = number(getattr(row, "amount", None)) if keep_amount else None
        if amount is not None and amount <= 0:
            amount = None
        turnover = number(getattr(row, "turnover_rate", None)) if keep_turnover else None
        if turnover is not None and turnover < 0:
            turnover = None
        at = datetime.combine(day, datetime.min.time(), BEIJING)
        bar = {"at": at.isoformat(timespec="seconds"), "open": opened, "high": high, "low": low, "close": closed}
        if volume is not None:
            bar["volume"] = volume
        if amount is not None:
            bar["amount"] = amount
        if turnover is not None:
            bar["turnover_ratio"] = turnover
        bars[at] = bar
    return bars


def _parse_minute_rows(rows, *, expected_code, start, end, adjust, share_factor):
    bars = {}
    for row in rows:
        if getattr(row, "fs_code", "") != expected_code:
            continue
        raw_time = str(getattr(row, "trade_time", ""))
        try:
            at = datetime.strptime(raw_time, "%Y%m%d%H%M%S").replace(tzinfo=BEIJING)
        except ValueError:
            continue
        if not start <= at.date() <= end:
            continue
        opened, high, low, closed = map(number, (row.open, row.high, row.low, row.close))
        if None in (opened, high, low, closed) or not low <= min(opened, closed) <= max(opened, closed) <= high:
            continue
        if adjust == 0 and low <= 0:
            continue
        volume = number(getattr(row, "volume", None))
        volume = volume * share_factor if volume is not None and volume >= 0 else None
        amount = number(getattr(row, "amount", None))
        if amount is not None and amount < 0:
            amount = None
        bars[at] = {
            "at": at.isoformat(timespec="seconds"),
            "open": opened,
            "high": high,
            "low": low,
            "close": closed,
            "volume": volume,
            "amount": amount,
        }
    return bars


def finshare_series(args):
    configure_finshare()
    from finshare.models import AdjustmentType

    full_code, raw_code, em_market, share_factor, is_hk, baostock_ok = finshare_security(args.code)
    adjust_map = {0: AdjustmentType.NONE, 1: AdjustmentType.PREVIOUS, 2: AdjustmentType.POST}
    adjustment = adjust_map[args.adjust]
    klt_map = {1: 101, 2: 102, 3: 103}

    bars = {}
    if args.period in klt_map:
        try:
            em = _eastmoney_source(expected_code=raw_code, expected_market=em_market, klt=klt_map[args.period])
            rows = em.get_historical_data(full_code, args.start, args.end, adjustment)
            data = (em.last_response or {}).get("data") if isinstance(em.last_response, dict) else None
            klines = data.get("klines") if isinstance(data, dict) else None
            if klines:
                bars = _parse_em_klines(klines, start=args.start, end=args.end, adjust=args.adjust, share_factor=share_factor)
            elif rows:
                bars = _parse_history_rows(
                    rows, expected_code=full_code, start=args.start, end=args.end,
                    adjust=args.adjust, share_factor=share_factor, keep_turnover=False, keep_amount=True,
                )
        except Exception as exc:
            print(f"FinShare 东财 K 线失败: {exc}", file=sys.stderr)
    elif args.period == 5:
        try:
            em = _eastmoney_source(expected_code=raw_code, expected_market=em_market)
            start_dt = datetime.combine(args.start, datetime.min.time(), BEIJING)
            end_dt = datetime.combine(args.end, datetime.max.time(), BEIJING)
            rows = em.get_minutely_data(full_code, start_dt, end_dt, freq=5, adjustment=adjustment)
            data = (em.last_response or {}).get("data") if isinstance(em.last_response, dict) else None
            klines = data.get("klines") if isinstance(data, dict) else None
            if klines:
                bars = _parse_em_klines(klines, start=args.start, end=args.end, adjust=args.adjust, share_factor=share_factor)
            elif rows:
                bars = _parse_minute_rows(
                    rows, expected_code=full_code, start=args.start, end=args.end,
                    adjust=args.adjust, share_factor=share_factor,
                )
        except Exception as exc:
            print(f"FinShare 东财分钟线失败: {exc}", file=sys.stderr)

    if not bars and args.period == 1 and not is_hk:
        if baostock_ok:
            try:
                from finshare.sources.baostock_source import BaoStockDataSource

                bs = BaoStockDataSource()
                bs.request_interval = 0
                rows = bs.get_historical_data(full_code, args.start, args.end, adjustment)
                bars = _parse_history_rows(
                    rows, expected_code=full_code, start=args.start, end=args.end,
                    adjust=args.adjust, share_factor=share_factor, keep_turnover=True, keep_amount=True,
                )
            except Exception as exc:
                print(f"FinShare BaoStock 日 K 失败: {exc}", file=sys.stderr)
        # Tencent's FinShare adapter hard-codes qfq when given AdjustmentType.NONE; only use it for adjusted series.
        if not bars and args.adjust in (1, 2):
            try:
                from finshare.sources.tencent_source import TencentDataSource

                tx = TencentDataSource()
                tx.request_interval = 0
                rows = tx.get_historical_data(full_code, args.start, args.end, adjustment)
                bars = _parse_history_rows(
                    rows, expected_code=full_code, start=args.start, end=args.end,
                    adjust=args.adjust, share_factor=share_factor, keep_turnover=False, keep_amount=False,
                )
            except Exception as exc:
                print(f"FinShare 腾讯日 K 失败: {exc}", file=sys.stderr)

    if not bars:
        raise ValueError("FinShare 未返回有效 K 线")
    return [bars[at] for at in sorted(bars)]


def _em_snapshot(code, kind):
    full_code, raw_code, _, share_factor, is_hk, _ = finshare_security(code)
    em = _eastmoney_source(expected_code=raw_code)
    em.get_snapshot_data(full_code)
    data = (em.last_response or {}).get("data") if isinstance(em.last_response, dict) else None
    if not isinstance(data, dict):
        return None
    got_code = data.get("f57")
    if got_code is not None and str(got_code) != raw_code:
        raise ValueError("东财返回的证券与请求代码不一致")
    decimals = data.get("f59")
    if not isinstance(decimals, int) or not 0 <= decimals <= 6:
        decimals = 3 if (is_hk or kind == "etf") else 2
    price = scaled_price_units(data.get("f43"), decimals)
    ts = number(data.get("f86"))
    if price <= 0 or ts is None or ts <= 0:
        return None
    at = datetime.fromtimestamp(int(ts), BEIJING)
    if _is_future_same_day(at):
        return None
    high = scaled_price_units(data.get("f44"), decimals)
    low = scaled_price_units(data.get("f45"), decimals)
    if high > 0 and low > 0 and high < low:
        high, low = 0, 0
    volume = number(data.get("f47"))
    volume = volume * share_factor if volume is not None and volume > 0 else None
    amount = number(data.get("f48"))
    amount = amount if amount is not None and amount > 0 else None
    return {
        "previous_close": scaled_price_units(data.get("f60"), decimals),
        "open": scaled_price_units(data.get("f46"), decimals),
        "high": high,
        "low": low,
        "volume": volume,
        "amount": amount,
        "last": {"at": at.isoformat(timespec="seconds"), "price": price, "average": 0},
    }


def _sina_snapshot(code):
    full_code, raw_code, _, share_factor, is_hk, _ = finshare_security(code)
    if is_hk:
        return None
    sina = _sina_source()
    snap = sina.get_snapshot_data(full_code)
    if snap is None:
        return None
    # Verify the raw Sina payload actually carried an exchange date and time instead of datetime.now().
    match = re.search(rf'var hq_str_(?:sh|sz|bj){re.escape(raw_code)}=["\']([^"\']*)["\']', sina.last_text)
    if not match:
        return None
    parts = match.group(1).split(",")
    if len(parts) < 32 or not parts[30] or not parts[31]:
        return None
    try:
        at = datetime.strptime(f"{parts[30]} {parts[31]}", "%Y-%m-%d %H:%M:%S").replace(tzinfo=BEIJING)
    except ValueError:
        return None
    if _is_future_same_day(at):
        return None
    price = price_units(snap.last_price)
    if price <= 0:
        return None
    high, low = price_units(snap.day_high), price_units(snap.day_low)
    if high > 0 and low > 0 and high < low:
        high, low = 0, 0
    volume = number(snap.volume)
    volume = volume * share_factor if volume is not None and volume > 0 else None
    amount = number(snap.amount)
    amount = amount if amount is not None and amount > 0 else None
    return {
        "previous_close": price_units(snap.prev_close),
        "open": price_units(snap.day_open),
        "high": high,
        "low": low,
        "volume": volume,
        "amount": amount,
        "last": {"at": at.isoformat(timespec="seconds"), "price": price, "average": 0},
    }


def _em_intraday_minutes(code, expected_day=None):
    from finshare.models import AdjustmentType

    full_code, raw_code, em_market, share_factor, _, _ = finshare_security(code)
    em = _eastmoney_source(expected_code=raw_code, expected_market=em_market)
    now = datetime.now(BEIJING)
    rows = em.get_minutely_data(full_code, now - timedelta(days=5), now, freq=1, adjustment=AdjustmentType.NONE)
    data = (em.last_response or {}).get("data") if isinstance(em.last_response, dict) else None
    prev_close = price_units(data.get("preKPrice")) if isinstance(data, dict) and data.get("preKPrice") else 0

    points = {}
    klines = data.get("klines") if isinstance(data, dict) else None
    if klines:
        for line in klines:
            parts = str(line).split(",")
            if len(parts) < 7:
                continue
            at = None
            for fmt in ("%Y-%m-%d %H:%M:%S", "%Y-%m-%d %H:%M"):
                try:
                    at = datetime.strptime(parts[0].strip(), fmt).replace(tzinfo=BEIJING)
                    break
                except ValueError:
                    continue
            if at is None or _is_future_same_day(at):
                continue
            price = price_units(parts[2])
            if price <= 0:
                continue
            vol = number(parts[5])
            vol = vol * share_factor if vol is not None and vol > 0 else 0.0
            amt = number(parts[6])
            amt = amt if amt is not None and amt > 0 else 0.0
            points[at] = (price, vol, amt)
    elif rows:
        for row in rows:
            if getattr(row, "fs_code", "") != full_code:
                continue
            try:
                at = datetime.strptime(str(row.trade_time), "%Y%m%d%H%M%S").replace(tzinfo=BEIJING)
            except ValueError:
                continue
            if _is_future_same_day(at):
                continue
            price = price_units(row.close)
            if price <= 0:
                continue
            vol = number(getattr(row, "volume", None))
            vol = vol * share_factor if vol is not None and vol > 0 else 0.0
            amt = number(getattr(row, "amount", None))
            amt = amt if amt is not None and amt > 0 else 0.0
            points[at] = (price, vol, amt)

    if not points:
        return [], prev_close
    target_day = expected_day or max(points).date()
    day_times = sorted(at for at in points if at.date() == target_day)
    if not day_times:
        return [], prev_close

    minutes = []
    cum_vol = 0.0
    cum_amt = 0.0
    for at in day_times:
        price, vol, amt = points[at]
        cum_vol += vol
        cum_amt += amt
        avg = price_units(cum_amt / cum_vol) if cum_vol > 0 and cum_amt > 0 else price
        minutes.append({"at": at.isoformat(timespec="seconds"), "price": price, "average": avg})
    return minutes, prev_close


def finshare_quote(args):
    started = time.monotonic()
    quote = None
    em_failed = False
    for idx, reader in enumerate((
        lambda: _em_snapshot(args.code, args.kind),
        lambda: _sina_snapshot(args.code),
    )):
        try:
            quote = reader()
            if quote:
                break
        except Exception as exc:
            print(f"FinShare 快照读取失败: {exc}", file=sys.stderr)
        if idx == 0:
            em_failed = True

    minutes = []
    minute_error = ""
    if args.minutes or quote is None:
        elapsed = time.monotonic() - started
        if quote is not None and (elapsed >= 3.5 or (em_failed and elapsed >= 2.0)):
            # Preserve the valid Sina snapshot instead of risking Go's FinShare timeout on a slow EastMoney minute call.
            minute_error = "FinShare 未返回有效分时"
        else:
            expected_day = datetime.fromisoformat(quote["last"]["at"]).date() if quote else None
            try:
                minutes, prev_close = _em_intraday_minutes(args.code, expected_day=expected_day)
            except Exception as exc:
                print(f"FinShare 分时读取失败: {exc}", file=sys.stderr)
                minutes, prev_close = [], 0
            if not minutes:
                minute_error = "FinShare 未返回有效分时" if args.minutes else ""
            elif quote is None:
                last = dict(minutes[-1])
                now = datetime.now(BEIJING).replace(microsecond=0)
                last_at = datetime.fromisoformat(last["at"])
                if last_at > now and (last_at - now) <= timedelta(minutes=2):
                    last["at"] = now.isoformat(timespec="seconds")
                quote = {
                    "previous_close": prev_close,
                    "open": 0,
                    "high": 0,
                    "low": 0,
                    "volume": None,
                    "amount": None,
                    "last": last,
                }
            elif quote["previous_close"] <= 0 and prev_close > 0:
                quote["previous_close"] = prev_close
    if not args.minutes:
        minutes, minute_error = [], ""

    if quote is None:
        raise ValueError("FinShare 未返回有效报价")
    quote["minutes"] = minutes
    quote["minute_error"] = minute_error
    return quote


def finshare_opening_price(args):
    target_day = args.day.isoformat()
    for reader in (
        lambda: _em_snapshot(args.code, args.kind),
        lambda: _sina_snapshot(args.code),
    ):
        try:
            snap = reader()
            if snap and snap["open"] > 0 and snap["last"]["at"][:10] == target_day:
                return snap["open"]
        except Exception as exc:
            print(f"FinShare 快照开盘价失败: {exc}", file=sys.stderr)
    try:
        bars = finshare_series(argparse.Namespace(code=args.code, start=args.day, end=args.day, period=1, adjust=0))
        for bar in bars:
            if bar["at"][:10] == target_day and (price := price_units(bar["open"])) > 0:
                return price
    except Exception as exc:
        print(f"FinShare 日 K 开盘价失败: {exc}", file=sys.stderr)
    return 0


def finshare_daily(args):
    bars = finshare_series(argparse.Namespace(code=args.code, start=args.start, end=args.end, period=1, adjust=1))
    rows = []
    for bar in bars:
        volume, amount = bar.get("volume"), bar.get("amount")
        if volume is None or amount is None:
            raise ValueError("FinShare 日线缺少成交量或成交额")
        rows.append({
            "trade_date": bar["at"][:10],
            "open": bar["open"],
            "high": bar["high"],
            "low": bar["low"],
            "close": bar["close"],
            "volume": int(round(volume)),
            "amount": amount,
        })
    if not rows:
        raise ValueError("FinShare 未返回有效日线")
    return json.dumps(rows, ensure_ascii=False)


def finshare_etfs():
    em = _eastmoney_source()
    rows = em.get_etf_list()
    if em.failed or not rows:
        raise ValueError("FinShare ETF 名单请求不完整")
    if em.etf_total and len(rows) < em.etf_total:
        raise ValueError("FinShare ETF 名单未加载完整")
    funds = {}
    for row in rows:
        code = str(row.get("code", "")).strip()
        name = str(row.get("name", "")).strip()
        if re.fullmatch(r"[0-9]{6}", code) and name:
            funds[code] = name
    if not funds:
        raise ValueError("FinShare 未返回场内 ETF 名单")
    return [{"stock_code": code, "short_name": funds[code]} for code in sorted(funds)]


def finshare_flows(args):
    full_code, raw_code, em_market, _, _, _ = finshare_security(args.code)
    em = _eastmoney_source(expected_code=raw_code, expected_market=em_market)
    em.get_money_flow_stock(full_code)
    data = (em.last_response or {}).get("data") if isinstance(em.last_response, dict) else None
    klines = data.get("klines") if isinstance(data, dict) else None
    if not klines:
        raise ValueError("FinShare 未返回资金流向")
    end_text = args.end.isoformat()
    rows = []
    for line in klines:
        parts = str(line).split(",")
        if len(parts) < 6:
            continue
        trade_date = parts[0].strip()
        if not re.fullmatch(r"[0-9]{4}-[0-9]{2}-[0-9]{2}", trade_date) or trade_date > end_text:
            continue
        rows.append({
            "trade_date": trade_date,
            "main_net_inflow": number(parts[1]),
            "sm_net_inflow": number(parts[2]),
            "mid_net_inflow": number(parts[3]),
            "lg_net_inflow": number(parts[4]),
            "max_net_inflow": number(parts[5]),
        })
    if not rows:
        raise ValueError("FinShare 未返回有效资金流向")
    return sorted(rows, key=lambda row: row["trade_date"], reverse=True)[:20]


def _feature_client():
    import requests
    from finshare.stock.feature.client import FeatureClient

    class Client(FeatureClient):
        def __init__(self):
            super().__init__()
            self.request_interval = 0
            self.failed = False

        def _make_request(self, url, params=None, headers=None):
            req_headers = {**EM_HEADERS, **(headers or {})}
            try:
                response = requests.get(url, params=params, headers=req_headers, timeout=(3, 4))
                if response.status_code >= 400:
                    self.failed = True
                    return None
                return response.json()
            except Exception:
                self.failed = True
                return None

    return Client()


def _financial_client():
    import requests
    from finshare.stock.financial.client import FinancialClient

    class Client(FinancialClient):
        def __init__(self):
            super().__init__()
            self.request_interval = 0
            self.last_response = None
            self.failed = False

        def _make_request(self, url, params=None, headers=None):
            req_headers = {**EM_HEADERS, "Referer": "https://emweb.securities.eastmoney.com/", **(headers or {})}
            try:
                response = requests.get(url, params=params, headers=req_headers, timeout=(3, 4))
                if response.status_code >= 400:
                    self.failed = True
                    return None
                payload = response.json()
                self.last_response = payload
                return payload
            except Exception:
                self.failed = True
                return None

    return Client()


def finshare_billboard(args, load_adata):
    full_code, _, _, _, _, _ = finshare_security(args.code)
    ymd = args.date.strftime("%Y%m%d")
    client = _feature_client()
    frame = client.get_lhb(ymd, ymd)
    if client.failed:
        raise ValueError("FinShare 龙虎榜查询失败")

    listings = []
    published = not frame.empty
    if published:
        for row in frame.itertuples(index=False):
            fs_code = str(getattr(row, "fs_code", "")).strip()
            if fs_code.split(".")[0] != args.code:
                continue
            listings.append({
                "reason": str(getattr(row, "reason", "") or "").strip(),
                "a_buy_amount": number(getattr(row, "buy_amount", None)),
                "a_sell_amount": number(getattr(row, "sell_amount", None)),
                "a_net_amount": number(getattr(row, "net_buy_amount", None)),
            })

    result = {"published": published, "records": listings}
    if listings:
        seats = []
        client.failed = False
        detail = client.get_lhb_detail(full_code, ymd)
        if not client.failed and not detail.empty:
            default_reason = listings[0]["reason"] if len(listings) == 1 else ""
            for row in detail.itertuples(index=False):
                name = str(getattr(row, "broker_name", "") or "").strip()
                if not name:
                    continue
                seats.append({
                    "reason": default_reason,
                    "operate_name": name,
                    "a_buy_amount": number(getattr(row, "buy_amount", None)),
                    "a_sell_amount": number(getattr(row, "sell_amount", None)),
                    "a_net_amount": number(getattr(row, "net_amount", None)),
                })
        if seats:
            result["seats"] = seats
        else:
            try:
                adata = load_adata()
                date_text = args.date.isoformat()
                amounts = ("a_buy_amount", "a_sell_amount", "a_net_amount")
                seat_frame = adata.sentiment.hot.get_a_list_info(args.code, report_date=date_text)
                seat_frame = seat_frame.drop_duplicates(subset=["reason", "operate_code"]) if not seat_frame.empty else seat_frame
                result["seats"] = records(seat_frame, ("reason", "operate_name"), amounts)
            except Exception as exc:
                print(f"get_a_list_info: {exc}", file=sys.stderr)
                result["seat_error"] = "买卖席位加载失败，请刷新龙虎榜"
    return result


def finshare_report(args):
    full_code, _, _, _, _, _ = finshare_security(args.code)
    client = _financial_client()
    client.get_financial_indicator(full_code)
    if client.failed:
        raise ValueError("FinShare 财务摘要查询失败")
    result = (client.last_response or {}).get("result") if isinstance(client.last_response, dict) else None
    items = (result or {}).get("data") if isinstance(result, dict) else None
    if not items:
        raise ValueError("FinShare 未返回财务摘要")
    rows = []
    for item in items:
        if not isinstance(item, dict):
            continue
        report_date = str(item.get("REPORT_DATE") or "")[:10].strip()
        if not re.fullmatch(r"[0-9]{4}-[0-9]{2}-[0-9]{2}", report_date):
            continue
        notice_date = str(item.get("NOTICE_DATE") or "")[:10].strip()
        rows.append({
            "report_date": report_date,
            "notice_date": notice_date if re.fullmatch(r"[0-9]{4}-[0-9]{2}-[0-9]{2}", notice_date) else "",
            "basic_eps": number(item.get("EPSJB")),
            "net_asset_ps": number(item.get("BPS")),
            "total_rev": number(item.get("TOTALOPERATEREVE")),
            "net_profit_attr_sh": number(item.get("PARENTNETPROFIT")),
            "roe_wtd": number(item.get("ROEJQ")),
        })
    if not rows:
        raise ValueError("FinShare 未返回有效财务摘要")
    return max(rows, key=lambda row: row["report_date"])


def stocks():
    from adata.common.utils.code_utils import exchange_suffix
    from adata.stock.cache import get_code_csv_path

    rows = []
    with open(get_code_csv_path(), encoding="utf-8", newline="") as file:
        for row in csv.DictReader(file):
            code = row["stock_code"]
            exchange = exchange_suffix.get(code[:2])
            if exchange and not code.startswith(("20", "90")):
                rows.append({
                    "stock_code": code,
                    "short_name": row["short_name"].replace(" ", ""),
                    "exchange": exchange[1:],
                    "list_date": row.get("list_date2") or "",
                })
    if not rows:
        raise ValueError("AData 内置股票列表为空")
    return json.dumps(sorted(rows, key=lambda row: row["stock_code"]), ensure_ascii=False)


def finshare_stocks():
    from finshare import get_stock_list

    rows = []
    for row in get_stock_list():
        code, name, market = row.get("code"), row.get("name"), row.get("market")
        if isinstance(code, str) and isinstance(name, str) and type(market) is int:
            rows.append({"code": code, "name": name, "market": market})
    return rows


def etfs():
    import requests

    response = requests.get("https://fund.eastmoney.com/ETFN_jzzzl.html", timeout=(3, 8))
    response.raise_for_status()
    return parse_etfs(response.content.decode("gb18030"))


def parse_etfs(page):
    table = re.search(r'<table\b[^>]*\bid="oTable"[^>]*>(.*?)</table>', page, re.S)
    funds = {}
    if table:
        link = r'<a\b[^>]*\bhref="(?:https?:)?//fund\.eastmoney\.com/([0-9]{6})\.html"[^>]*>([^<]+)</a>'
        for code, name in re.findall(link, table[1]):
            name = unescape(name).strip()
            if name:
                funds[code] = name
    if not funds:
        raise ValueError("未返回场内 ETF 名单")
    return [{"stock_code": code, "short_name": funds[code]} for code in sorted(funds)]


def daily(adata, args):
    bars = adata.stock.market.get_market(
        stock_code=args.code,
        start_date=args.start.isoformat(),
        end_date=args.end.isoformat(),
        k_type=1,
        adjust_type=1,
    )
    if bars.empty:
        raise ValueError("AData 未返回日线，请检查股票代码、日期范围和网络")
    columns = ["trade_date", "open", "high", "low", "close", "volume", "amount"]
    bars = bars.loc[:, columns].sort_values("trade_date")
    if bars.isna().any().any():
        raise ValueError("AData 返回的日线缺少字段值")
    return bars.to_json(orient="records", double_precision=15)


def series_request(request, method, url, *, adjust=None, **kwargs):
    from requests.exceptions import ConnectionError, Timeout

    if adjust is not None:
        ths = re.fullmatch(
            r"https?://d\.10jqka\.com\.cn(/v6/line/hs_[0-9]{6}/[012])1(/(?:last36000|today)\.js)", url,
        )
        if ths:
            # The AData adapter hard-codes forward adjustment for every request.
            url = f"https://d.10jqka.com.cn{ths[1]}{adjust}{ths[2]}"
            return request(method=method, url=url, **kwargs)

    secure_url = url.replace("http://push2his.eastmoney.com/", "https://push2his.eastmoney.com/", 1)
    if secure_url != "https://push2his.eastmoney.com/api/qt/stock/kline/get":
        return request(method=method, url=url, **kwargs)
    params = dict(kwargs.get("params") or {})
    secid = params.get("secid", "")
    # AData uses the Shanghai market only for codes starting with 6.
    if isinstance(secid, str) and re.fullmatch(r"0\.5[0-9]{5}", secid):
        params["secid"] = "1." + secid[2:]
    params.pop("_", None)  # Remove the SDK's fixed cache-busting timestamp.
    kwargs["params"] = params
    kwargs["headers"] = {**EM_HEADERS, **(kwargs.get("headers") or {})}
    if adjust is not None:
        # Reserve the remaining time for a different provider.
        return request(method=method, url=secure_url, **kwargs)
    try:
        response = request(method=method, url=secure_url, **kwargs)
        if response.status_code not in (500, 502, 503, 504):
            return response
    except (ConnectionError, Timeout):
        pass
    return request(method=method, url=url, **kwargs)


def series_bars(frame, args):
    if isinstance(frame, Exception):
        raise frame
    fields = ["open", "high", "low", "close", "volume", "amount", "pre_close", "turnover_ratio"]
    bars = {}
    for row in frame.reindex(columns=["trade_time", *fields]).itertuples(index=False, name=None):
        try:
            at = datetime.fromisoformat(str(row[0]))
        except ValueError:
            continue
        at = at.replace(tzinfo=BEIJING) if at.tzinfo is None else at.astimezone(BEIJING)
        if not args.start <= at.date() <= args.end:
            continue
        bar = dict(zip(fields, map(number, row[1:])))
        low, high, opened, closed = (bar[name] for name in ("low", "high", "open", "close"))
        if None in (low, high, opened, closed) or not low <= min(opened, closed) <= max(opened, closed) <= high:
            continue
        if args.adjust == 0 and low <= 0:
            continue
        for field in ("volume", "amount", "turnover_ratio"):
            if bar[field] is not None and bar[field] < 0:
                bar[field] = None
        bars[at] = {"at": at.isoformat(timespec="seconds"), **bar}
    return bars


def ths_series(adata, args):
    fund = adata.fund.market
    frame = fund.get_market_etf(
        fund_code=args.code, k_type=args.period, start_date=args.start.isoformat(), end_date=args.end.isoformat(),
    )
    bars = series_bars(frame, args)
    today = datetime.now(BEIJING).date()
    if not bars or args.period != 1 or not args.start <= today <= args.end:
        return bars
    last_day = max(bars).date()
    if last_day >= today:
        return bars

    # The daily history file usually ends before the current trading session.
    try:
        current = fund.get_market_etf_current(args.code)
        if isinstance(current, Exception):
            raise current
        current = series_bars(current.rename(columns={"price": "close"}), args)
        bars.update((at, bar) for at, bar in current.items() if last_day < at.date() <= today)
    except Exception as exc:
        print(f"同花顺当日日 K 读取失败: {exc}", file=sys.stderr)
    return bars


def series(adata, args):
    frame = adata.stock.market.get_market(
        stock_code=args.code, start_date=args.start.isoformat(), end_date=args.end.isoformat(),
        k_type=args.period, adjust_type=args.adjust,
    )
    bars = series_bars(frame, args)
    if not bars and args.period in (1, 2, 3):
        try:
            bars = ths_series(adata, args)
        except Exception as exc:
            print(f"同花顺 K 线读取失败: {exc}", file=sys.stderr)
    if not bars:
        raise ValueError("AData 未返回有效 K 线，请稍后重试")
    return json.dumps([bars[at] for at in sorted(bars)])


def records(frame, text_fields, number_fields=()):
    import pandas as pd

    fields = [*text_fields, *number_fields]
    rows = []
    for row in frame.reindex(columns=fields).itertuples(index=False, name=None):
        values = {key: str(value).strip() if not pd.isna(value) else ""
                  for key, value in zip(text_fields, row)}
        values.update(zip(number_fields, map(number, row[len(text_fields):])))
        rows.append(values)
    return rows


def sectors(adata, args):
    frame = adata.stock.info.get_plate_east(args.code)
    rows = records(frame, ("plate_code", "plate_name", "plate_type"))
    return [row for row in rows if row["plate_name"]]


def flows(adata, args):
    frame = adata.stock.market.get_capital_flow(args.code, end_date=args.end.isoformat())
    rows = records(frame, ("trade_date",), (
        "main_net_inflow", "max_net_inflow", "lg_net_inflow", "mid_net_inflow", "sm_net_inflow",
    ))
    return sorted((row for row in rows if row["trade_date"]), key=lambda row: row["trade_date"], reverse=True)[:20]


def billboard(adata, args):
    date_text = args.date.isoformat()
    frame = adata.sentiment.hot.list_a_list_daily(report_date=date_text)
    amounts = ("a_buy_amount", "a_sell_amount", "a_net_amount")
    rows = records(frame, ("stock_code", "reason"), amounts)
    listings = [row for row in rows if row["stock_code"] == args.code]
    result = {"published": bool(rows), "records": listings}
    if listings:
        try:
            frame = adata.sentiment.hot.get_a_list_info(args.code, report_date=date_text)
            frame = frame.drop_duplicates(subset=["reason", "operate_code"]) if not frame.empty else frame
            result["seats"] = records(frame, ("reason", "operate_name"), amounts)
        except Exception as exc:
            print(f"get_a_list_info: {exc}", file=sys.stderr)
            result["seat_error"] = "买卖席位加载失败，请刷新龙虎榜"
    return result


def popular(adata, args):
    frame = adata.sentiment.hot.hot_rank_100_ths()
    rows = records(frame, ("stock_code", "short_name", "hot_value"), ("rank", "change_pct"))
    ranked = []
    for row in rows:
        rank = row["rank"]
        if re.fullmatch(r"[0-9]{6}", row["stock_code"]) and rank is not None and rank.is_integer() and 1 <= rank <= 100:
            row["rank"] = int(rank)
            ranked.append(row)
    if not ranked:
        raise ValueError("AData 未返回有效热度榜单")
    return sorted(ranked, key=lambda row: row["rank"])


def report(adata, args):
    frame = adata.stock.finance.get_core_index(args.code)
    rows = records(frame, ("report_date", "notice_date"), (
        "basic_eps", "net_asset_ps", "total_rev", "net_profit_attr_sh", "roe_wtd",
    ))
    return max((row for row in rows if row["report_date"]), key=lambda row: row["report_date"], default=None)


def calendar(adata, args):
    from adata.stock.cache.calendar import get_csv_path

    # AData 2.9.5 ships 2026.csv but its hard-coded cache-year list ends in 2025.
    path = get_csv_path(args.year)
    if os.path.isfile(path):
        with open(path, encoding="utf-8", newline="") as file:
            rows = list(csv.DictReader(file))
    else:
        frame = adata.stock.info.trade_calendar(args.year)
        rows = records(frame, ("trade_date",), ("trade_status",))
    days = sorted({date.fromisoformat(row["trade_date"]).isoformat() for row in rows
                   if number(row["trade_status"]) == 1 and row["trade_date"].startswith(f"{args.year}-")})
    if not days:
        raise ValueError("AData 未返回交易日历")
    return days


def normalize_intraday(bars):
    if isinstance(bars, Exception):
        raise bars
    if bars.empty:
        raise ValueError("未返回分时数据")

    points = {}
    for row in bars.reindex(columns=["trade_time", "price", "change", "avg_price"]).itertuples(index=False):
        try:
            at = datetime.fromisoformat(row.trade_time)
            at = at.replace(tzinfo=BEIJING) if at.tzinfo is None else at.astimezone(BEIJING)
            price = price_units(row.price)
        except (DecimalException, TypeError, ValueError):
            continue
        if price > 0 and not _is_future_same_day(at):
            points[at] = (price, row.price, row.change, price_units(row.avg_price))
    if not points:
        raise ValueError("分时数据缺少有效价格或时间")

    latest = max(points)
    _, price, change, _ = points[latest]
    try:
        previous_close = price_units(Decimal(str(price)) - Decimal(str(change)))
    except (DecimalException, ValueError):
        previous_close = 0
    return {
        "previous_close": previous_close,
        "minutes": [
            {"at": at.isoformat(timespec="seconds"), "price": points[at][0], "average": points[at][3]}
            for at in sorted(points) if at.date() == latest.date()
        ],
    }


def intraday(adata, args):
    from adata.common import requests

    # Time out inside the SDK so a slow provider leaves time for its fallback.
    requests.request = partial(requests.request, timeout=(3, 4), times=1)
    # The SDK's THS minute feed accepts both A-share and ETF codes.
    providers = [adata.fund.market.get_market_etf_min]
    if args.kind == "stock":
        providers.append(adata.stock.market.get_market_min)
    for provider in providers:
        try:
            return json.dumps(normalize_intraday(provider(args.code)))
        except Exception as exc:
            print(f"{provider.__name__}: {exc}", file=sys.stderr)
    raise ValueError(f"{args.code} 暂无分时行情，请检查代码或稍后刷新")


def opening_price(adata, args):
    day = args.day.isoformat()
    # The THS current quote covers mainland stocks as well as ETFs.
    providers = [partial(adata.fund.market.get_market_etf_current, args.code)]
    if args.kind == "stock":
        providers.append(partial(
            adata.stock.market.get_market,
            stock_code=args.code, start_date=day, end_date=day, k_type=1, adjust_type=0,
        ))
    for provider in providers:
        try:
            bars = provider()
            if isinstance(bars, Exception):
                raise bars
            for trade_date, opened in bars.reindex(columns=["trade_date", "open"]).itertuples(index=False, name=None):
                if str(trade_date) == day and (price := price_units(opened)) > 0:
                    return price
        except Exception as exc:
            print(f"开盘价读取失败: {exc}", file=sys.stderr)
    return 0


def _load_adata(command, args):
    import py_mini_racer

    # AData 2.9.5 also imports the old nested module name.
    py_mini_racer.py_mini_racer = py_mini_racer
    import adata
    from adata.common import requests

    if command not in ("stocks", "daily"):
        requests.request = partial(requests.request, timeout=(3, 4), times=1)
        if command == "series":
            adjust = args.adjust if args.period in (1, 2, 3) else None
            requests.request = partial(series_request, requests.request, adjust=adjust)
        elif command == "opening-price" and args.kind == "stock":
            requests.request = partial(series_request, requests.request)
    return adata


def main():
    parser = argparse.ArgumentParser()
    commands = parser.add_subparsers(dest="command", required=True)
    commands.add_parser("stocks", help="读取 AData 内置股票列表")
    commands.add_parser("etfs", help="读取场内 ETF 名单")
    commands.add_parser("finshare-stocks", help="读取 FinShare 在线 A 股名单")
    for command, help_text in (("daily", "查询前复权日线"), ("series", "查询指定周期 K 线")):
        query = commands.add_parser(command, help=help_text)
        query.add_argument("code", type=stock_code)
        query.add_argument("start", type=date.fromisoformat)
        query.add_argument("end", type=date.fromisoformat)
    query.add_argument("period", type=int, choices=(1, 2, 3, 5))
    query.add_argument("adjust", type=int, choices=(0, 1, 2))
    fs_series = commands.add_parser("finshare-series", help="读取 FinShare K 线")
    fs_series.add_argument("code", type=security_code)
    fs_series.add_argument("start", type=date.fromisoformat)
    fs_series.add_argument("end", type=date.fromisoformat)
    fs_series.add_argument("period", type=int, choices=(1, 2, 3, 5))
    fs_series.add_argument("adjust", type=int, choices=(0, 1, 2))
    fs_quote = commands.add_parser("finshare-quote", help="读取 FinShare 实时报价与分时")
    fs_quote.add_argument("kind", choices=("stock", "etf"))
    fs_quote.add_argument("code", type=security_code)
    fs_quote.add_argument("minutes", type=int, choices=(0, 1))
    minute = commands.add_parser("intraday", help="查询最新一日的分时行情")
    opening = commands.add_parser("opening-price", help="查询指定交易日的开盘价")
    for query in (minute, opening):
        query.add_argument("kind", choices=("stock", "etf"))
        query.add_argument("code", type=stock_code)
    opening.add_argument("day", type=date.fromisoformat)
    for command in ("sectors", "flows", "billboard", "report"):
        analysis = commands.add_parser(command)
        analysis.add_argument("code", type=stock_code)
        if command == "flows":
            analysis.add_argument("end", type=date.fromisoformat)
        if command == "billboard":
            analysis.add_argument("date", type=date.fromisoformat)
    commands.add_parser("popular")
    commands.add_parser("calendar").add_argument("year", type=int)
    args = parser.parse_args()
    if args.command in ("daily", "series", "finshare-series") and args.start > args.end:
        parser.error("开始日期不能晚于结束日期")

    if args.command == "finshare-stocks":
        with redirect_stdout(sys.stderr):
            rows = finshare_stocks()
        print(json.dumps(rows, ensure_ascii=False))
        return
    if args.command == "finshare-series":
        with redirect_stdout(sys.stderr):
            rows = finshare_series(args)
        print(json.dumps(rows, ensure_ascii=False))
        return
    if args.command == "finshare-quote":
        with redirect_stdout(sys.stderr):
            quote = finshare_quote(args)
        print(json.dumps(quote, ensure_ascii=False))
        return
    if args.command == "etfs":
        with redirect_stdout(sys.stderr):
            try:
                rows = finshare_etfs()
            except Exception as exc:
                print(f"FinShare ETF 名单失败，回退东财页面: {exc}", file=sys.stderr)
                rows = etfs()
        print(json.dumps(rows, ensure_ascii=False))
        return

    with redirect_stdout(sys.stderr):
        adata_cache = []

        def load_adata():
            if not adata_cache:
                adata_cache.append(_load_adata(args.command, args))
            return adata_cache[0]

        if args.command == "daily":
            try:
                output = finshare_daily(args)
            except Exception as exc:
                print(f"FinShare 日线失败，回退 AData: {exc}", file=sys.stderr)
                output = daily(load_adata(), args)
        elif args.command == "opening-price":
            price = finshare_opening_price(args)
            if price <= 0:
                price = opening_price(load_adata(), args)
            output = json.dumps(price, ensure_ascii=False)
        elif args.command == "flows":
            try:
                rows = finshare_flows(args)
            except Exception as exc:
                print(f"FinShare 资金流向失败，回退 AData: {exc}", file=sys.stderr)
                rows = flows(load_adata(), args)
            output = json.dumps(rows, ensure_ascii=False)
        elif args.command == "billboard":
            try:
                result = finshare_billboard(args, load_adata)
            except Exception as exc:
                print(f"FinShare 龙虎榜失败，回退 AData: {exc}", file=sys.stderr)
                result = billboard(load_adata(), args)
            output = json.dumps(result, ensure_ascii=False)
        elif args.command == "report":
            try:
                result = finshare_report(args)
            except Exception as exc:
                print(f"FinShare 财务摘要失败，回退 AData: {exc}", file=sys.stderr)
                result = report(load_adata(), args)
            output = json.dumps(result, ensure_ascii=False)
        elif args.command == "stocks":
            load_adata()
            output = stocks()
        elif args.command == "intraday":
            output = intraday(load_adata(), args)
        elif args.command == "series":
            output = series(load_adata(), args)
        else:
            readers = {"sectors": sectors, "popular": popular, "calendar": calendar}
            output = json.dumps(readers[args.command](load_adata(), args), ensure_ascii=False)
    print(output)


if __name__ == "__main__":
    try:
        main()
    except Exception as exc:
        sys.exit(f"{exc}")

# Daily Telegram discovery report

The API server sends one daily Telegram summary when the feature is enabled. It does not depend on the optional collection worker being running.

## Configuration

Set these server environment variables privately (never commit their values):

- `TELEGRAM_BOT_TOKEN`: token issued by BotFather.
- `TELEGRAM_REPORT_CHAT_ID`: private chat ID or channel ID where the bot may post.

The admin Settings page exposes the enabled switch, local send time, and IANA timezone. The initial timezone is `Asia/Tehran`; the initial send time is 09:00. Enabling the report is rejected until both delivery environment variables are present.

## Reporting window and metrics

A report sent on a local calendar date summarizes the previous completed local calendar day. It contains:

- the number of unique configs whose first database record was created during that day;
- the number of distinct sources with a recorded fetch snapshot during that day.

Duplicate counts are intentionally omitted because the current source/config link model does not preserve a complete per-snapshot duplicate count. A source is counted as checked if it has at least one fetch snapshot, including a failed fetch.

## Delivery and restart behavior

The server checks the schedule every 15 seconds. The report date is the primary key in `telegram_daily_reports`. The server claims the date in the database before calling Telegram, so a restart or multiple server instances cannot send the same report date twice. Delivery outcomes are stored as `sent` or `failed`; error codes are redacted and never include the bot token.

This is an at-most-once policy: a failed delivery is recorded and is not automatically retried for that date. This avoids duplicate messages if Telegram accepted a message but the connection failed before the server received the response. A row left in `sending` indicates that the process stopped during delivery; it is not automatically resent.

The bot token is never returned by the settings API or written to application logs.

# Telegram channel ingestion

- Ingestion is through Telegram Bot API webhook updates only.
- Each channel must be explicitly allowlisted by an administrator using its negative numeric chat ID and public username. The bot must be added to the channel and be allowed to receive channel posts.
- Only new `channel_post` updates are accepted. Groups, private chats, edits, unknown channels and disabled channels are ignored.
- The webhook validates `X-Telegram-Bot-Api-Secret-Token` using constant-time comparison. Configure `TELEGRAM_WEBHOOK_SECRET` with at least 16 characters.
- Update IDs are deduplicated under a PostgreSQL advisory transaction lock. Message content is parsed in memory and is not retained. Imported configs use the existing encrypted import path and remain private.
- The application does not call Telegram's API or need a bot token. Configure the webhook separately through a trusted operator workflow.
- Bot API cannot read arbitrary public-channel history. MTProto/TDLib history import is out of scope and needs separate review.

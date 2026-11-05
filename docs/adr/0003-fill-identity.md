# Fill Identity is the Order plus cumulative filled quantity

The same Fill can reach us twice, once from the trade-updates stream and again from the REST backfill, and Alpaca documents no identifier shared by both sources (the stream's execution ID is not formally specified, and nothing says it matches the REST activity ID). We identify a Fill by its Order plus the Order's cumulative filled quantity after it, which both sources report and which is unique within an Order because each Fill increases it. Deduplicating on an ID that differs between sources would post the same Fill twice.

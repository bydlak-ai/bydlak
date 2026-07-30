# Model context limits

The composer shows the selected model's capacity in tokens. Focus or hover over **Context** for the endpoint identity, exact model ID, limit source, and latest response usage. Usage belongs to the last response, not necessarily the currently selected model. A missing limit or missing usage is **unknown**. A catalog limit is **reported** by the endpoint, not measured usage.

To override a missing or incorrect capacity, copy the endpoint identity from the composer or `/api/models`. Add `context_limits` to the host's `settings.json`, preserving other settings, then restart Bydlak:

```json
{
  "context_limits": {
    "http://localhost:8080": { "local-model": 32768 }
  }
}
```

Use the displayed identity verbatim (including any `#` suffix identifying a deployment path). A positive token count for that endpoint and exact model takes precedence over the live catalog and is labeled **configured**. Remove the entry to restore catalog behavior. This is a catalog/display setting; it does not change the provider's actual capacity or the engine's compaction policy.

# LinkedIn post copy — Sprouter launch

Your AI features are only as reliable as the model behind them.

Rate limits. Outages. Slow responses. One bad provider, and your product goes down with it.

So I built **Sprouter**, a self-hosted AI gateway that routes every request to the right model and fails over automatically when one breaks.

In the demo below, 10 of my 11 configured models are failing, and reliability is still 100%.

What it does:
🔁 Ordered fallback queue with automatic failover and circuit breaking
⚡ Auto-Routing: benchmarks every model and sends traffic to the fastest healthy one
🔌 OpenAI, Gemini, Claude, OpenRouter, NVIDIA NIM, Ollama, or any OpenAI-compatible API
🏷️ Capability and language-aware routing (vision, audio, PDF, tools, code, 20+ languages)
🧩 Drop-in OpenAI-compatible endpoint: keep your existing SDK and just change the base URL
🧪 Live Playground with streaming, reasoning traces, and image/audio/PDF/video attachments
📜 Request logs with the full fallback chain, latency, tokens, and raw upstream errors
🔒 Single Go binary, embedded dashboard, SQLite, AES-256-GCM encrypted provider keys

I'd love feedback from anyone running LLMs in production. What's the worst provider outage you've had to work around?

#AI #LLM #DevTools #GoLang #AIEngineering #MLOps #SelfHosted

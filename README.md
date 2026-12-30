# [bydlak](https://bydlak.dev/)

A local coding agent for your browser and terminal. Bring your own model. Your sessions and search index stay on your machine.

[Download for macOS or Linux](https://github.com/bydlak-ai/bydlak/releases/latest) · [Get started](docs/getting-started.md) · [Security](docs/security.md)

```sh
bydlak search "where do we retry failed requests?"
```

![Median search time and recall within about 2,000 tokens: Bydlak 1.9 ms and 99%, Semble 4.8 ms and 98%, ripgrep terms 11.5 ms and 31.4%, ripgrep literal 10.4 ms and 5.9%.](docs/search.svg)

[51 held-out queries across 10 repositories](benchmark/codeintel/README.md). Bydlak and Semble used warm indexes. ripgrep searched without an index.

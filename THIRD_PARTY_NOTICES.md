# Third-Party Notices & License Boundary

`tsubasa-manager` itself is licensed under the **MIT License** (see [`LICENSE`](LICENSE)).

## Upstream Components (Not Bundled / License-Isolated)

| Project | Repository | License | Relationship to Tsubasa Manager |
| --- | --- | --- | --- |
| **Tsubasa** | `https://github.com/AFK-in-RL/tsubasa` | **PolyForm Noncommercial License 1.0.0** | **Not imported into `go.mod`, not copied, not bundled.** Used only conceptually as the wire protocol documented by the upstream project. |
| **Yamabiko** | `https://github.com/AFK-in-RL/yamabiko` | **PolyForm Noncommercial License 1.0.0** | **Not imported, not copied, not bundled.** Executed strictly as an independent external subprocess. Users download official releases directly from GitHub (or use Manager's SHA-256-verified installer). |
| **Mihomo** | `https://github.com/MetaCubeX/mihomo` | **GPL-3.0** | **Not imported or modified.** Manager generates standard YAML configurations, Proxy Providers, and Clash Verge Rev extend scripts consumed by an external Mihomo core. |
| **sing-box** | `https://github.com/SagerNet/sing-box` | **GPL-3.0** | **Not imported or modified.** Manager exports standard sing-box JSON configuration. |
| **v2rayNG** | `https://github.com/2dust/v2rayNG` | **GPL-3.0** | **Not imported or modified.** Manager exports standard Base64 `socks://` URI lists compatible with `SocksFmt`. |

> **Commercial Use / Redistribution Warning:**  
> Both Tsubasa and Yamabiko are licensed under **PolyForm Noncommercial 1.0.0**, which prohibits commercial use without separate authorization from their author. Do not redistribute Yamabiko or Tsubasa binaries inside commercial products without obtaining explicit permission from the upstream rights holder.

## Go Direct Dependencies (MIT / BSD / ISC)

- `github.com/go-chi/chi/v5` — MIT License
- `modernc.org/sqlite` — BSD-3-Clause License (pure Go SQLite)
- `gopkg.in/yaml.v3` — MIT / Apache-2.0 License
- `github.com/skip2/go-qrcode` — MIT License
- `golang.org/x/crypto` — BSD-3-Clause License
- `golang.org/x/sync` — BSD-3-Clause License
- `golang.org/x/sys` — BSD-3-Clause License

## Web Frontend Dependencies

- `vue`, `vue-router`, `pinia` — MIT License
- `naive-ui` — MIT License
- `echarts` — Apache-2.0 License
- `tailwindcss` — MIT License
- `qrcode` — MIT License
- `jsqr` — Apache-2.0 License
- `@vicons/ionicons5` — MIT License

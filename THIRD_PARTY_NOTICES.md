# License and credits

Harnessdoctor is an open-source project from Dreamhuggers Pte. Ltd., Singapore. The root LICENSE contains the GNU Affero General Public License v3.0, under which the project is licensed (AGPL-3.0-only), Copyright (c) 2026 Dreamhuggers Pte. Ltd. and harnessdoctor contributors; releases up to 0.6.6 were published under the MIT license and stay under it. Vendored components, fonts and bundled dependencies retain their own notices.

| Component | Where to find its notice |
|---|---|
| Dostoevsky, including HyperLogLog and the latency histogram | vendor/github.com/rodriveracom/dostoevsky/LICENSE and licenses/dostoevsky.txt |
| Dreamhuggers visual language and supplied design kit | web/brand/LICENSE and licenses/dreamhuggers-brand.txt |
| Space Grotesk, Source Serif 4, JetBrains Mono, Instrument Sans and Spline Sans Mono | web/public/fonts/OFL-*.txt and licenses/ |
| React, React DOM, scheduler, Next.js, Lucide, Tailwind and bundled frontend dependencies | licenses/ and license notices embedded by the frontend build |
| Go runtime and its bundled dependencies | licenses/go.txt and licenses/go-bundled-dependencies.txt |

The dependency versions used to rebuild the daemon and UI are pinned in go.mod, vendor/modules.txt and web/package-lock.json.

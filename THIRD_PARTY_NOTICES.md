# License and credits

Harnessdoctor is an open-source project from Dreamhuggers Pte. Ltd., Singapore. The root LICENSE contains the MIT license and attribution for the project. Vendored components, fonts and bundled dependencies retain their own notices.

| Component | Where to find its notice |
|---|---|
| Dostoevsky, including HyperLogLog and the latency histogram | vendor/github.com/rodriveracom/dostoevsky/LICENSE and licenses/dostoevsky.txt |
| golang.org/x/sys | vendor/golang.org/x/sys/LICENSE and vendor/golang.org/x/sys/PATENTS |
| Dreamhuggers visual language and supplied design kit | web/brand/LICENSE and licenses/dreamhuggers-brand.txt |
| Space Grotesk, Source Serif 4 and JetBrains Mono | web/public/fonts/OFL-*.txt and licenses/ |
| React, React DOM, scheduler, Next.js, Lucide, Tailwind and bundled frontend dependencies | licenses/ and license notices embedded by the frontend build |
| Go runtime and its bundled dependencies | licenses/go.txt and licenses/go-bundled-dependencies.txt |

The dependency versions used to rebuild the daemon and UI are pinned in go.mod, vendor/modules.txt and web/package-lock.json.

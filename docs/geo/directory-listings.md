# Directory listings on product pages

Last verified: 2027-01-01 (CST). Tracking issue: [#873](https://github.com/wujunhui99/agents_im/issues/873).

The official product pages have a dedicated `#directory-listings` section for reciprocal links required by independent MCP directories and registries. This keeps every backlink visible, named, and easy to add later.

## Current listings

| Product page | Directory | Listing URL | Badge |
| --- | --- | --- | --- |
| `https://agtim.io/agents-im.html` | Glama | `https://glama.ai/mcp/connectors/io.agtim/agents-im` | `.../io.agtim/agents-im/badges/score.svg` |
| `https://mail.agtim.io/agent-mail.html` | Glama | `https://glama.ai/mcp/connectors/io.agtim/agent-mail` | `.../io.agtim/agent-mail/badges/score.svg` |

The Glama links satisfy the backlink rule of `punkpeye/awesome-remote-mcp-servers` ([CONTRIBUTING.md](https://github.com/punkpeye/awesome-remote-mcp-servers/blob/main/CONTRIBUTING.md)): a visible link from an official website page back to the Glama connector listing, with the page URL in the PR description. The upstream list does not prescribe anchor text or badge markup; the official Glama score badge and a visible Glama label make the destination recognizable.

## Adding another directory backlink

1. Confirm the directory has a listing for the product and capture the exact listing URL.
2. Append one `<li>` inside the existing `<ul class="directory-listings">` on each affected page. Keep the visible directory name, its matching listing URL, and an optional official badge image together:

```html
<li>
  <a class="directory-listing" data-directory="example" href="https://directory.example/listing">
    <img
      class="directory-listing__badge"
      src="https://directory.example/official-badge.svg"
      width="110"
      height="20"
      loading="lazy"
      decoding="async"
      alt="Product name — Example directory badge"
    />
    <span class="directory-listing__body">
      <span class="directory-listing__name">Example Directory</span>
      <span class="directory-listing__desc">One line describing what the listing shows.</span>
    </span>
  </a>
</li>
```

If a directory has no official badge image, omit the `<img>`; the shared flex layout still shows the name and description. Follow the directory's own display rules, keep the copy factual, and never add a hidden or icon-only link. If an old plain bullet for the same listing is still in the Explore links, remove it to avoid duplication.
3. Extend the static tests in `web/src/test/directoryListings.test.ts` and `mail-web/src/test/directoryListings.test.ts` for the new listing.
4. Run the affected frontend gates (`npm run lint`, `npm run test:run`, `npm run build`), deploy, and verify the live pages.

## Source files

- `web/public/agents-im.html` — Agents IM product page markup
- `web/public/geo.css` — Agents IM shared directory listing styles
- `mail-web/public/agent-mail.html` — Agent Mail product page markup
- `mail-web/public/legal.css` — Agent Mail shared directory listing styles

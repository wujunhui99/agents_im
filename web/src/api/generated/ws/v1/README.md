# Generated ws.v1 TypeScript bindings

Do not edit `ws.proto`, `ws_pb.js` or `ws_pb.d.ts` by hand.

- Source of truth: `github.com/wujunhui99/agents_im_protocol`,
  `proto/ws/v1/ws.proto` (tag `v0.5.0`).
- Regenerate: `npm --prefix web run gen:ws`
  (script: [`web/scripts/gen-ws-protocol.sh`](../../../../../scripts/gen-ws-protocol.sh)).
- Toolchain: `protobufjs-cli@1.3.3` (`pbjs -t static-module -w es6 --force-number`)
  + `pbts`; runtime `protobufjs@7.6.6` (pinned in `web/package.json`).
- Wire encoding: a WebSocket binary message carries a 4-byte big-endian
  length prefix followed by a `ws.v1.ServerFrame` / `ws.v1.ClientFrame`.
  The generated module is bundled by Vite; `npm run build` is fully offline.

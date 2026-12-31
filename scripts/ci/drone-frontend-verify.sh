#!/usr/bin/env bash
set -euo pipefail

npm --prefix web ci --prefer-offline
npm --prefix web run lint
npm --prefix web run test:run
npm --prefix web run build

npm --prefix console-web ci --prefer-offline
npm --prefix console-web run lint
npm --prefix console-web run test:run
npm --prefix console-web run build

# Multi-stage image build for the web workspace, used by Kaniko in CI.
# Builds web, mail-web and console-web. Their API clients default to the serving
# origin (VITE_API_BASE_URL empty) and call /c/<domain> or /agent/<domain>.
FROM docker.io/library/node:22-alpine AS build
WORKDIR /app
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
ARG WEB_ASSET_BASE=/
ENV WEB_ASSET_BASE=${WEB_ASSET_BASE}
RUN npm run build

FROM docker.io/library/node:22-alpine AS mail-build
WORKDIR /app
COPY mail-web/package.json mail-web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY mail-web/ ./
ARG VITE_API_BASE_URL=
ENV VITE_API_BASE_URL=${VITE_API_BASE_URL}
RUN npm run build

FROM docker.io/library/node:22-alpine AS console-build
WORKDIR /app
COPY console-web/package.json console-web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY console-web/ ./
ARG VITE_API_BASE_URL=
ENV VITE_API_BASE_URL=${VITE_API_BASE_URL}
RUN npm run build

FROM docker.io/library/nginx:1.29-alpine
COPY --from=build /app/dist/ /usr/share/nginx/html/
COPY --from=mail-build /app/dist/ /usr/share/nginx/mail/
COPY --from=console-build /app/dist/ /usr/share/nginx/console/
COPY deploy/web/nginx.conf /etc/nginx/conf.d/default.conf

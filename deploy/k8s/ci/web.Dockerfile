# Multi-stage image build for the web workspace, used by Kaniko in CI.
FROM docker.io/library/node:22-alpine AS build
WORKDIR /app
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
ARG VITE_API_BASE_URL=/api
# Production default stays the existing agtim.xyz BFF. The UAT Woodpecker build
# overrides this with the same-origin /payment-api (uat.agtim.xyz) so UAT
# traffic never reaches the production payment BFF.
ARG VITE_PAYMENT_API_URL=https://agtim.xyz/payment-api
ARG WEB_ASSET_BASE=/
ENV VITE_API_BASE_URL=${VITE_API_BASE_URL} \
    VITE_PAYMENT_API_URL=${VITE_PAYMENT_API_URL} \
    WEB_ASSET_BASE=${WEB_ASSET_BASE}
RUN npm run build

FROM docker.io/library/nginx:1.29-alpine
COPY --from=build /app/dist/ /usr/share/nginx/html/
COPY deploy/web/nginx.conf /etc/nginx/conf.d/default.conf

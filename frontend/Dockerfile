# syntax=docker/dockerfile:1
# Hub web app: built once, served by Nuxt's own Node server (it adds the security headers in nuxt.config routeRules).
# The API address is read at start from NUXT_PUBLIC_API_BASE.
FROM node:24-alpine AS build
WORKDIR /src
COPY package.json package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY . .
RUN npm run build

FROM node:24-alpine
WORKDIR /app
COPY --from=build --chown=node:node /src/.output /app
USER node
ENV NODE_ENV=production HOST=0.0.0.0 PORT=3000
EXPOSE 3000
CMD ["node", "server/index.mjs"]

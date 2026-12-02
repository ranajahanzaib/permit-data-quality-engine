FROM node:latest AS build
WORKDIR /app
RUN npm install --global pnpm@latest
COPY package.json pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile
COPY . .
ARG NEXT_PUBLIC_PERMITSIGNAL_MAP_TILES
ARG NEXT_PUBLIC_PERMITSIGNAL_MAP_ATTRIBUTION
ENV NEXT_PUBLIC_PERMITSIGNAL_MAP_TILES=${NEXT_PUBLIC_PERMITSIGNAL_MAP_TILES}
ENV NEXT_PUBLIC_PERMITSIGNAL_MAP_ATTRIBUTION=${NEXT_PUBLIC_PERMITSIGNAL_MAP_ATTRIBUTION}
RUN pnpm build
FROM node:latest
WORKDIR /app
ENV NODE_ENV=production
RUN npm install --global pnpm@latest
COPY --from=build /app ./
EXPOSE 3000
CMD ["pnpm","start"]

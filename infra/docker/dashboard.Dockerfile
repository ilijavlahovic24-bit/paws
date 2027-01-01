FROM node:24-alpine AS build
WORKDIR /app
COPY services/dashboard/package*.json ./
RUN npm ci
COPY services/dashboard ./
ARG VITE_API_URL=http://localhost:8091
ENV VITE_API_URL=$VITE_API_URL
RUN npm run build

FROM nginxinc/nginx-unprivileged:1.29-alpine
COPY infra/docker/nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=build /app/dist /usr/share/nginx/html
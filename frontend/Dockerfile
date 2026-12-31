# ---- Etapa 1: compilación ----
FROM node:24-alpine AS builder

WORKDIR /app

# Cache de dependencias: solo se invalida si cambia package-lock.json
COPY package.json package-lock.json ./
RUN npm ci

COPY . .

RUN npm run build

# ---- Etapa 2: servidor estático ----
FROM nginx:1.29-alpine

# Valores por defecto para Docker Compose; Cloud Run los sobrescribe.
ENV NGINX_PORT=80 \
    BACKEND_UPSTREAM=http://backend:8080 \
    NGINX_ENVSUBST_FILTER="^(NGINX_PORT|BACKEND_UPSTREAM)$"

COPY nginx.conf /etc/nginx/templates/default.conf.template
COPY --from=builder /app/dist /usr/share/nginx/html

EXPOSE 80

CMD ["nginx", "-g", "daemon off;"]

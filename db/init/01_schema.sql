-- ============================================================
-- VirtualHike - Esquema inicial de la base de datos
-- Ejecutado automáticamente por PostgreSQL al inicializar
-- un volumen de datos vacío.
-- ============================================================

-- 1. Tabla de usuarios (autenticados vía Google OAuth)
CREATE TABLE IF NOT EXISTS users (
    id SERIAL PRIMARY KEY,
    google_id VARCHAR(255) UNIQUE NOT NULL,
    email VARCHAR(255),
    name VARCHAR(255),
    avatar_url TEXT,
    google_access_token TEXT,
    google_refresh_token TEXT,
    google_token_expiry TIMESTAMP WITH TIME ZONE,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
);

-- 2. Catálogo estático de las 5 rutas (1 por continente)
CREATE TABLE IF NOT EXISTS routes (
    id SERIAL PRIMARY KEY,
    name VARCHAR(150) NOT NULL,
    continent VARCHAR(50) UNIQUE NOT NULL,
    description TEXT,
    total_distance_km NUMERIC(8, 2) NOT NULL CHECK (total_distance_km > 0),
    path_geojson JSONB NOT NULL
);

-- 3. Progreso del usuario en cada ruta (resuelve la relación N:M)
CREATE TABLE IF NOT EXISTS user_routes (
    id SERIAL PRIMARY KEY,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    route_id INTEGER NOT NULL REFERENCES routes(id) ON DELETE RESTRICT,
    status VARCHAR(20) NOT NULL DEFAULT 'IN_PROGRESS'
        CHECK (status IN ('IN_PROGRESS', 'COMPLETED')),
    distance_walked_km NUMERIC(8, 2) NOT NULL DEFAULT 0.00 CHECK (distance_walked_km >= 0),
    started_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP,
    completed_at TIMESTAMP WITH TIME ZONE,
    last_sync_at TIMESTAMP WITH TIME ZONE
);

-- Regla de negocio a nivel de BD: máximo 1 ruta en curso por usuario
CREATE UNIQUE INDEX IF NOT EXISTS idx_one_active_route_per_user
ON user_routes (user_id)
WHERE status = 'IN_PROGRESS';

-- 4. Registro diario de pasos sincronizados
CREATE TABLE IF NOT EXISTS daily_activity (
    id SERIAL PRIMARY KEY,
    user_route_id INTEGER NOT NULL REFERENCES user_routes(id) ON DELETE CASCADE,
    activity_date DATE NOT NULL,
    steps INTEGER NOT NULL DEFAULT 0 CHECK (steps >= 0),
    distance_km NUMERIC(8, 2) NOT NULL DEFAULT 0.00 CHECK (distance_km >= 0),
    UNIQUE (user_route_id, activity_date)
);

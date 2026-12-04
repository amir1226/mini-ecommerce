CREATE TABLE IF NOT EXISTS accounts (
    id            UUID PRIMARY KEY,
    name          VARCHAR(24) NOT NULL,
    -- Stored in lower case, so the unique constraint ignores case
    email         VARCHAR(254) NOT NULL UNIQUE CHECK (email = LOWER(email)),
    -- bcrypt hash, never the password
    password_hash TEXT NOT NULL,
    role          VARCHAR(16) NOT NULL DEFAULT 'customer' CHECK (role IN ('customer', 'admin'))
);

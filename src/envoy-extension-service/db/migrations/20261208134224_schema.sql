-- +goose Up
CREATE TYPE user_role AS ENUM ('user', 'admin');

CREATE TABLE user_account (
    id uuid PRIMARY KEY DEFAULT uuid_generate_v4(),
    name text NOT NULL,
    email text NOT NULL,
    sub text NOT NULL UNIQUE,
    role user_role NOT NULL DEFAULT 'user',
    customer_id text NOT NULL
);

CREATE TABLE project (
    id uuid PRIMARY KEY DEFAULT uuid_generate_v4(),
    source_id text NOT NULL UNIQUE,
    name text NOT NULL UNIQUE,
    customer_id text NOT NULL
);

CREATE TABLE project_member (
    project_id uuid NOT NULL REFERENCES project (id),
    user_id uuid NOT NULL REFERENCES user_account (id),
    PRIMARY KEY (project_id, user_id)
);

CREATE TABLE apikey (
    id uuid PRIMARY KEY DEFAULT uuid_generate_v4(),
    apikey text NOT NULL UNIQUE,
    description text,
    user_id uuid NOT NULL REFERENCES user_account (id),
    project_id uuid REFERENCES project (id),
    expires_at timestamp NOT NULL,
    UNIQUE (user_id, project_id)
);


-- +goose Down
DROP TABLE apikey;
DROP TABLE project_member;
DROP TABLE project;
DROP TABLE user_account;
DROP TYPE user_role;

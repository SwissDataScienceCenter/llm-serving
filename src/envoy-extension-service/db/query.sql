-- name: GetUser :one
SELECT * FROM user_account
WHERE sub = $1 LIMIT 1;

-- name: ListUsers :many
SELECT * FROM user_account
ORDER BY name;

-- name: UpsertUser :one
INSERT INTO user_account (
    name, email, sub, role, customer_id
) VALUES (
    $1, $2, $3, $4, $5
)
ON CONFLICT (sub)
DO UPDATE SET name=$1, email=$2, role=$4, customer_id=$5 
RETURNING *;

-- name: UpdateUser :one
UPDATE user_account
SET name = $2,
    email = $3,
    customer_id = $4
WHERE id = $1
RETURNING *;

-- name: DeleteUser :exec
DELETE FROM user_account
WHERE id = $1;

-- name: UpsertProject :one
INSERT INTO project (
    source_id, name,  customer_id
) VALUES (
    $1, $2, $3
)
ON CONFLICT (source_id)
DO UPDATE SET name=$2, customer_id=$3
RETURNING *;

-- name: GetProject :one
SELECT *
FROM project
WHERE source_id=$1;

-- name: ListProjects :many
SELECT * FROM project
ORDER BY name;

-- name: UpdateProject :one
UPDATE project
SET name=$2,
    customer_id=$3
WHERE id=$1
RETURNING *;

-- name: DeleteProject :exec
SELECT * FROM project
WHERE id = $1;

-- name: AddProjectMember :exec
INSERT INTO project_member (
    project_id, user_id
) VALUES (
    $1, $2
)
ON CONFLICT (project_id, user_id) DO NOTHING;

-- name: RemoveProjectMember :exec
DELETE FROM project_member
WHERE project_id = $1 AND user_id = $2;

-- name: GetMemberProjects :many
SELECT
    project_member.project_id,
    project.name,
    project.customer_id
FROM project_member
INNER JOIN project ON project.id=project_member.project_id
WHERE user_id = $1;

-- name: AddApiKey :one
INSERT INTO apikey (
    apikey,  description, user_id, project_id, expires_at
) VALUES (
    $1, $2, $3, $4, $5
)
RETURNING *;

-- name: DeleteApiKey :exec
DELETE FROM apikey
WHERE id=$1;

-- name: GetUserKeys :many
SELECT
    apikey.*,
    COALESCE(project.customer_id, user_account.customer_id) as customer_id
FROM apikey
INNER JOIN user_account ON apikey.user_id = user_account.id
LEFT JOIN project ON apikey.project_id=project.id
WHERE user_id=$1;

-- name: GetKey :one
SELECT
    apikey.id,
    apikey.apikey,
    apikey.expires_at,
    user_account.name,
    user_account.email,
    user_account.sub,
    user_account.customer_id as user_customer_id,
    project.name as project_name,
    project.customer_id as project_customer_id
FROM apikey
INNER JOIN user_account ON apikey.user_id = user_account.id
LEFT JOIN project ON apikey.project_id=project.id
WHERE  apikey.apikey=$1;

-- name: GetKeyById :one
SELECT
    apikey.id,
    apikey.apikey,
    apikey.expires_at,
    apikey.description,
    user_account.id as user_id,
    user_account.name,
    user_account.email,
    user_account.sub,
    user_account.customer_id as user_customer_id,
    project.name as project_name,
    project.customer_id as project_customer_id
FROM apikey
INNER JOIN user_account ON apikey.user_id = user_account.id
LEFT JOIN project ON apikey.project_id=project.id
WHERE apikey.id=$1;

-- name: UpdateKey :exec
UPDATE apikey
SET description=$2,
    expires_at=$3
WHERE id=$1;

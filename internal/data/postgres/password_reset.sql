-- name: LockAdminByEmail :one
-- FOR UPDATE makes simultaneous requests for one admin wait for each other,
-- so together they cannot get past the limits in CountRecentPasswordResets.
SELECT u.id
FROM users u
JOIN role r ON r.id = u.role_id
WHERE LOWER(u.email) = LOWER(sqlc.arg(email)::text)
  AND u.status = 'active'
  AND r.name = 'admin'
FOR UPDATE OF u;

-- name: CountRecentPasswordResets :one
SELECT
    COUNT(*) FILTER (WHERE created_at > NOW() - INTERVAL '1 minute') AS last_minute,
    COUNT(*) AS last_hour
FROM password_resets
WHERE user_id = $1 AND created_at > NOW() - INTERVAL '1 hour';

-- name: CreatePasswordReset :exec
INSERT INTO password_resets (user_id, token_hash, expires_at)
VALUES ($1, $2, NOW() + INTERVAL '10 minutes');

-- name: UsePasswordReset :one
-- Checks the link and marks it used in one step, so it only works once even
-- if two requests arrive together.
UPDATE password_resets pr
SET used_at = NOW()
FROM users u
JOIN role r ON r.id = u.role_id
WHERE pr.token_hash = $1
  AND pr.used_at IS NULL
  AND pr.expires_at > NOW()
  AND u.id = pr.user_id
  AND u.status = 'active'
  AND r.name = 'admin'
RETURNING u.id, u.email;

-- name: SetPasswordAndLogoutEverywhere :exec
UPDATE users
SET password_hash = $2, token_version = token_version + 1, updated_at = NOW()
WHERE id = $1;

-- name: CancelPendingResets :exec
-- Cancels the user's unused reset links and any unconfirmed new email.
WITH cancelled AS (
    UPDATE password_resets
    SET used_at = NOW()
    WHERE password_resets.user_id = $1 AND used_at IS NULL
)
DELETE FROM email_changes WHERE email_changes.user_id = $1;

-- name: SaveEmailChange :execrows
-- Changes 0 rows when the last code was sent less than a minute ago.
INSERT INTO email_changes (user_id, new_email, code_hash, expires_at)
VALUES ($1, $2, $3, NOW() + INTERVAL '10 minutes')
ON CONFLICT (user_id) DO UPDATE
SET new_email  = EXCLUDED.new_email,
    code_hash  = EXCLUDED.code_hash,
    attempts   = 0,
    created_at = NOW(),
    expires_at = EXCLUDED.expires_at
WHERE email_changes.created_at < NOW() - INTERVAL '1 minute';

-- name: TryEmailChange :one
-- Counts the attempt BEFORE the code is checked, so guesses sent at the same
-- time are all counted. Returns no row after 5 attempts or once expired.
UPDATE email_changes
SET attempts = attempts + 1
WHERE user_id = $1 AND attempts < 5 AND expires_at > NOW()
RETURNING new_email, code_hash;

-- name: DeleteEmailChange :execrows
DELETE FROM email_changes WHERE user_id = $1 AND code_hash = $2;

-- name: SetUserEmail :exec
UPDATE users SET email = sqlc.arg(email)::text, updated_at = NOW() WHERE id = $1;

-- name: SetFirstAdminEmail :execrows
-- Only when there is exactly one active admin and they have no email yet, so a
-- restart never replaces an email the owner set later.
UPDATE users
SET email = sqlc.arg(email)::text, updated_at = NOW()
WHERE users.email IS NULL
  AND users.status = 'active'
  AND users.role_id = (SELECT id FROM role WHERE name = 'admin')
  AND (SELECT COUNT(*) FROM users a JOIN role r ON r.id = a.role_id
       WHERE a.status = 'active' AND r.name = 'admin') = 1;

-- Each person who works on the admin page has a token of their own, so that the
-- log says who did what. ADMIN_TOKEN belongs to the owner, who adds the others.
create table admins (
  name       text primary key check (name ~ '^[a-z0-9._-]{2,40}$' and name <> 'owner'),
  token_hash bytea not null unique,
  created_at timestamptz not null default now()
);

-- Empty for what website owners did themselves, and for changes before this.
alter table audit_log add column who text not null default '';

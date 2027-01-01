-- Ad images are kept here. An address on someone else's server could show a
-- different picture after the review.
create table images (
  id          text primary key check (id ~ '^[0-9a-f]{64}$'), -- SHA-256 of the file
  kind        text not null check (kind in ('image/png', 'image/jpeg')),
  file        bytea not null check (length(file) <= 300000),
  uploaded_by uuid references advertisers(id) on delete set null,
  created_at  timestamptz not null default now(),
  used_at     timestamptz not null default now() -- when it was last put in an ad
);
create index images_uploader on images (uploaded_by, created_at);

-- The local demo has no https.
alter table campaigns drop constraint campaigns_image_url_check,
  add constraint campaigns_image_url_check check (image_url ~ '^https?://');

-- Ads with a picture from elsewhere go back to a person.
update campaigns set review_status = 'pending', review_notes = array['Upload the image again: it has to be kept here']
  where image_url is not null and review_status = 'approved';

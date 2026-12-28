-- +goose Up
ALTER TABLE metadata_providers ADD COLUMN default_language_iso TEXT NOT NULL DEFAULT '';
UPDATE metadata_providers SET default_language_iso = 'fr' WHERE id = 'bedetheque';
UPDATE metadata_providers SET default_language_iso = 'en' WHERE id = 'comicvine';

ALTER TABLE file_management_settings ADD COLUMN embed_comicinfo_pages INTEGER NOT NULL DEFAULT 0;

ALTER TABLE series ADD COLUMN language_iso TEXT NOT NULL DEFAULT '';
ALTER TABLE series ADD COLUMN genres TEXT NOT NULL DEFAULT '';
ALTER TABLE series ADD COLUMN tags TEXT NOT NULL DEFAULT '';
ALTER TABLE series ADD COLUMN imprint TEXT NOT NULL DEFAULT '';
ALTER TABLE series ADD COLUMN age_rating TEXT NOT NULL DEFAULT '';
ALTER TABLE series ADD COLUMN series_group TEXT NOT NULL DEFAULT '';
ALTER TABLE series ADD COLUMN community_rating REAL NOT NULL DEFAULT 0;

ALTER TABLE issues ADD COLUMN summary TEXT NOT NULL DEFAULT '';
ALTER TABLE issues ADD COLUMN inkers TEXT NOT NULL DEFAULT '';
ALTER TABLE issues ADD COLUMN colorists TEXT NOT NULL DEFAULT '';
ALTER TABLE issues ADD COLUMN letterers TEXT NOT NULL DEFAULT '';
ALTER TABLE issues ADD COLUMN cover_artists TEXT NOT NULL DEFAULT '';
ALTER TABLE issues ADD COLUMN editors TEXT NOT NULL DEFAULT '';
ALTER TABLE issues ADD COLUMN translators TEXT NOT NULL DEFAULT '';
ALTER TABLE issues ADD COLUMN imprint TEXT NOT NULL DEFAULT '';
ALTER TABLE issues ADD COLUMN genres TEXT NOT NULL DEFAULT '';
ALTER TABLE issues ADD COLUMN tags TEXT NOT NULL DEFAULT '';
ALTER TABLE issues ADD COLUMN age_rating TEXT NOT NULL DEFAULT '';
ALTER TABLE issues ADD COLUMN characters TEXT NOT NULL DEFAULT '';
ALTER TABLE issues ADD COLUMN teams TEXT NOT NULL DEFAULT '';
ALTER TABLE issues ADD COLUMN locations TEXT NOT NULL DEFAULT '';
ALTER TABLE issues ADD COLUMN story_arc TEXT NOT NULL DEFAULT '';
ALTER TABLE issues ADD COLUMN story_arc_number TEXT NOT NULL DEFAULT '';
ALTER TABLE issues ADD COLUMN community_rating REAL NOT NULL DEFAULT 0;

ALTER TABLE issue_external_ids ADD COLUMN external_url TEXT NOT NULL DEFAULT '';

ALTER TABLE book_files ADD COLUMN page_count INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE book_files DROP COLUMN page_count;
ALTER TABLE issue_external_ids DROP COLUMN external_url;

ALTER TABLE issues DROP COLUMN community_rating;
ALTER TABLE issues DROP COLUMN story_arc_number;
ALTER TABLE issues DROP COLUMN story_arc;
ALTER TABLE issues DROP COLUMN locations;
ALTER TABLE issues DROP COLUMN teams;
ALTER TABLE issues DROP COLUMN characters;
ALTER TABLE issues DROP COLUMN age_rating;
ALTER TABLE issues DROP COLUMN tags;
ALTER TABLE issues DROP COLUMN genres;
ALTER TABLE issues DROP COLUMN imprint;
ALTER TABLE issues DROP COLUMN translators;
ALTER TABLE issues DROP COLUMN editors;
ALTER TABLE issues DROP COLUMN cover_artists;
ALTER TABLE issues DROP COLUMN letterers;
ALTER TABLE issues DROP COLUMN colorists;
ALTER TABLE issues DROP COLUMN inkers;
ALTER TABLE issues DROP COLUMN summary;

ALTER TABLE series DROP COLUMN community_rating;
ALTER TABLE series DROP COLUMN series_group;
ALTER TABLE series DROP COLUMN age_rating;
ALTER TABLE series DROP COLUMN imprint;
ALTER TABLE series DROP COLUMN tags;
ALTER TABLE series DROP COLUMN genres;
ALTER TABLE series DROP COLUMN language_iso;

ALTER TABLE file_management_settings DROP COLUMN embed_comicinfo_pages;
ALTER TABLE metadata_providers DROP COLUMN default_language_iso;

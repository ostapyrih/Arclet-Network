ALTER TABLE accounts ADD COLUMN display_name text
    CHECK (char_length(display_name) <= 64 AND octet_length(display_name) <= 256);

ALTER TABLE developer_published_achievement_presentation
 ADD COLUMN icon_mono bytea CHECK (icon_mono IS NULL OR octet_length(icon_mono)=32),
 ADD COLUMN icon_color bytea CHECK (icon_color IS NULL OR octet_length(icon_color)=512);

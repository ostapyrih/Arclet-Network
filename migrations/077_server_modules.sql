-- The server module of a game is a separate build output, up to 1 MiB.
ALTER TABLE match_modules DROP CONSTRAINT match_modules_wasm_check,
 ADD CONSTRAINT match_modules_wasm_check CHECK(octet_length(wasm) BETWEEN 8 AND 1048576);
ALTER TABLE service_builds DROP CONSTRAINT service_builds_wasm_check,
 ADD CONSTRAINT service_builds_wasm_check CHECK(wasm IS NULL OR octet_length(wasm) BETWEEN 8 AND 1048576);

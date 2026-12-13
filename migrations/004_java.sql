ALTER TABLE commands DROP CONSTRAINT commands_operation_check,
 ADD CHECK(operation IN ('install','update','remove','import')),
 ADD COLUMN package bytea, ADD COLUMN expires timestamptz;
CREATE INDEX java_expiry ON commands(expires) WHERE package IS NOT NULL;

-- Release private data in the same transaction as the terminal state.
CREATE FUNCTION discard_package() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.state IN ('done','failed','cancelled','rejected') THEN
   NEW.package := NULL;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER command_cleanup BEFORE UPDATE OF state ON commands
 FOR EACH ROW EXECUTE FUNCTION discard_package();

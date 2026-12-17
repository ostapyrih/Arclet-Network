-- Optional operator-reviewed transaction only; never run through auto migrations.
DO $guard$
BEGIN
 IF current_database() <> 'arclet'
    OR to_regclass('public.developer_builds') IS NULL
    OR to_regclass('public.developer_projects') IS NULL
    OR to_regclass('arclet_cloud_data.cd_collections') IS NOT NULL THEN
  RAISE EXCEPTION 'expected the existing arclet database without Cloud Data; stop and inspect';
 END IF;
END;
$guard$;

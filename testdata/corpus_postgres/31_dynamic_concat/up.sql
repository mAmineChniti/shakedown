DO $$ DECLARE t text := 'logs'; BEGIN EXECUTE 'DROP TABLE ' || t; END $$;

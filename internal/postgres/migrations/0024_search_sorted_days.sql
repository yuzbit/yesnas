-- what someone confirmed about a document when scanning it; empty means as the rules say
ALTER TABLE search_sorted ADD COLUMN kind text NOT NULL DEFAULT '', ADD COLUMN began text NOT NULL DEFAULT '', ADD COLUMN ends text NOT NULL DEFAULT '';

-- which category someone says a document belongs to; empty means none
CREATE TABLE search_sorted (
    who   text NOT NULL,
    path  text NOT NULL,
    size  bigint NOT NULL,
    mtime bigint NOT NULL, -- with the size: finds a file that was moved
    topic text NOT NULL,
    PRIMARY KEY (who, path)
);

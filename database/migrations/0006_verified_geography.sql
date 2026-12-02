CREATE OR REPLACE FUNCTION permitsignal_safe_point(lon text, lat text)
RETURNS geometry(Point,4326)
LANGUAGE SQL
IMMUTABLE
STRICT
PARALLEL SAFE
AS $$
  SELECT CASE
    WHEN length(lon) <= 64 AND lon ~ '^[+-]?([0-9]+([.][0-9]*)?|[.][0-9]+)([eE][+-]?[0-9]+)?$' THEN
      CASE
        WHEN length(lat) <= 64 AND lat ~ '^[+-]?([0-9]+([.][0-9]*)?|[.][0-9]+)([eE][+-]?[0-9]+)?$' THEN
          CASE
            WHEN lon::numeric BETWEEN -180 AND 180 AND lat::numeric BETWEEN -90 AND 90
              THEN ST_SetSRID(ST_MakePoint(lon::double precision, lat::double precision), 4326)::geometry(Point,4326)
            ELSE NULL
          END
        ELSE NULL
      END
    ELSE NULL
  END
$$;

UPDATE canonical_permits
SET geom = permitsignal_safe_point(record #>> '{fields,longitude}', record #>> '{fields,latitude}')
WHERE geom IS DISTINCT FROM permitsignal_safe_point(record #>> '{fields,longitude}', record #>> '{fields,latitude}');

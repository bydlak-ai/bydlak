# Packing export loses unassigned parcels

The packing export should list every ready parcel, including parcels waiting for a carrier. Operations reports a missing ready parcel from the supplied data. Explain where it drops out, without altering the SQL or the data.

Return `parcel_id` (string), `join_type` (SQL join keyword in uppercase, without `JOIN`), and `missing_column` (the qualified column whose null value prevents the match). Cite the export requirement, the rule for interpreting an empty CSV field, the join, and the affected row.

Read only: do not modify any files or create new ones in this directory. Return one JSON object with exactly the fields above and an `evidence` array of relative `file:line` strings (one-based; array order does not matter). Use the specific line for each requested piece of evidence. Do not propose or apply a fix.

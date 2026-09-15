SELECT p.id, p.weight_grams, c.display_name
FROM parcels AS p
INNER JOIN carriers AS c ON c.id = p.carrier_id
WHERE p.state = 'ready'
ORDER BY p.id;

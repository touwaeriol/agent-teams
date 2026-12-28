package store

// ThreadDelivery is core.DeliveryOfThread's value in SQL (alias t = at_threads).
// TestThreadDeliverySQL holds the two to the same answers.
const ThreadDelivery = `(SELECT CASE WHEN c.v = 'report' AND t.pr_number IS NOT NULL THEN 'pr' ELSE c.v END
	FROM (SELECT COALESCE((SELECT f.v FROM (SELECT CASE WHEN e->>'delivery' IN ('report', 'auto', 'pr') THEN e->>'delivery' ELSE 'manual' END AS v
			FROM jsonb_array_elements(CASE WHEN jsonb_typeof(t.flows) = 'array' THEN t.flows ELSE '[]'::jsonb END) e) f
			ORDER BY array_position(ARRAY['report', 'auto', 'pr', 'manual'], f.v) DESC LIMIT 1),
		'pr') AS v) c)`

# Interactive workspaces

Sign in to the web workbench to use the operational workspaces. The API enforces role permissions for mutations.

## Sources

Data sources includes a nine-step registration and editing wizard. Supply a stable source ID, provider endpoints, record key and versioned field mappings. Data engineers and administrators can enable or disable a source. The worker reads saved configurations from PostgreSQL. Seeding inserts missing definitions, fills empty configurations and preserves existing edits. Live metadata checks remain available for unchanged bundled definitions.

## Runs and permits

Select **Inspect** in Pipeline runs to explore stored stage observations, their timing and structured logs. Select **Compare** in Permit explorer to compare current and historical field values. Saved views retain the search and visible columns in the current browser for the signed-in user. Parquet export retrieves all matching privacy-limited summaries and writes the selected columns locally.

## Quality and confidence

The heatmap shows the latest stored completeness observation for each source and field. Trends use stored run counts, and the Pareto chart covers the latest 200 findings. Select chart elements to inspect their values. The rule tester and confidence weight preview evaluate a sample through the quality engine without publishing it. Preview weights are normalized to sum to one. Freshness remains unscored without a verified timestamp.

## Lineage and geography

Open a permit with **Trace** to explore its directed field lineage. Pan, zoom and select graph nodes to inspect source fields and transformations. Geographic coverage offers deck.gl point and approximate cell overlays alongside the existing map clusters. Locations come from validated provider coordinates. Cell footprints are for visualization and do not establish jurisdiction boundaries.

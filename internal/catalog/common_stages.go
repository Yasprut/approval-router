package catalog

// RoutePositions composes configured common stages around a selected local
// layout. Empty stages are skipped later only when no applicable task uses them.
func (catalog *Catalog) RoutePositions(layoutID string) []Position {
	var result []Position
	appendPhase := func(phase string) {
		for _, stage := range catalog.graph.CommonStages {
			if stage.Phase == phase {
				result = append(result, Position{ID: stage.ID, Name: stage.Name, Kind: stage.Kind})
			}
		}
	}
	appendPhase("before_local")
	if layout, ok := catalog.layouts[layoutID]; ok {
		result = append(result, layout.Positions...)
	}
	appendPhase("after_local")
	return result
}

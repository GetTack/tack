package config

// down résout les étapes de tack down : le bloc down, ou à défaut ce que les
// sections release et compose permettent de déduire.
func (v *validator) down(spec *DownSpec, c *Compose, r *Release) []Step {
	base := fieldPath{"down"}
	if spec != nil {
		if r != nil {
			v.errorf(base, "interdit avec release : tack down y lance release.stop pour chaque emplacement")
			return nil
		}
		return v.steps(base.key("steps"), spec.Steps, c, nil, downSteps)
	}
	var steps []Step
	if r != nil {
		steps = r.downSteps(v.dir)
	}
	if c != nil {
		steps = append(steps, v.step(fieldPath{"compose"}, StepSpec{Uses: UsesStop}, c, downSteps))
	}
	return steps
}

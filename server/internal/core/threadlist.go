package core

// ListTextMax is how many characters thread lists keep of a thread's long texts (brief, summary,
// the lead's latest reply, the dispatch source message); GET /api/threads/{tid} sends them in full.
const ListTextMax = 300

// Listed is v as thread lists send it: the long texts cut to ListTextMax characters (Truncated
// set when any was) and, for an ended thread, its members without status (nobody works there any
// more). v itself is left as it is.
func (v ThreadView) Listed() ThreadView {
	cut := false
	v.Brief, v.Summary = clip(v.Brief, &cut), clip(v.Summary, &cut)
	if v.LeadLast != nil {
		l := *v.LeadLast
		l.Text = clip(l.Text, &cut)
		v.LeadLast = &l
	}
	if v.Dispatch != nil && v.Dispatch.Source != nil {
		d, s := *v.Dispatch, *v.Dispatch.Source
		s.Content = clip(s.Content, &cut)
		d.Source = &s
		v.Dispatch = &d
	}
	v.Truncated = cut
	if ThreadEnded(v.Status) {
		v.Members = withoutStatus(v.Members)
	}
	return v
}

// ListedViews applies Listed to each view.
func ListedViews(vs []ThreadView) []ThreadView {
	out := make([]ThreadView, len(vs))
	for i, v := range vs {
		out[i] = v.Listed()
	}
	return out
}

// clip cuts s to ListTextMax characters, setting *cut when it did.
func clip(s string, cut *bool) string {
	r := []rune(s)
	if len(r) <= ListTextMax {
		return s
	}
	*cut = true
	return string(r[:ListTextMax])
}

func withoutStatus(ms []EmployeeBrief) []EmployeeBrief {
	out := make([]EmployeeBrief, len(ms))
	for i, m := range ms {
		m.Status = nil
		out[i] = m
	}
	return out
}

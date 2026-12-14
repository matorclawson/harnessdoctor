package main

// historyPlace is a present-day lookup of a recorded directory. It cannot
// establish which repository occupied that directory when the session ran.
type historyPlace struct {
	Checkout string
	Partial  bool // the source metadata was only partially inspected
}

// historyPlaces reports both mapped candidates and those that cannot be
// resolved now. Consumers must not infer absence or live state from either.
func historyPlaces(scan historyScan) (map[string]historyPlace, []string) {
	mapped := make(map[string]historyPlace)
	var unresolved []string
	for _, id := range historyIDs(scan) {
		meta := scan.Sessions[id]
		root, _, ok := findCheckout(meta.CWD)
		if !ok {
			unresolved = append(unresolved, id)
			continue
		}
		mapped[id] = historyPlace{Checkout: root, Partial: meta.Partial}
	}
	return mapped, unresolved
}

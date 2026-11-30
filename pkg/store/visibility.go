package store

// HasStandingOfferTo reports whether the idea carries a standing (pending or
// accepted) offer to a repo for which owns returns true. A declined offer no
// longer reveals a private idea to the repo's owner.
//
// This is the single source of the offer-reveal rule shared by the HTTP API
// and the MCP get_idea tool; each caller supplies its own ownership check.
func (i *Idea) HasStandingOfferTo(owns func(repoID string) bool) bool {
	for _, o := range i.Offers {
		if o.Status == OfferDeclined {
			continue
		}
		if owns(o.RepoID) {
			return true
		}
	}
	return false
}

// OffersVisibleTo returns the offers a non-author may see: decided offers are
// public record, and a pending offer is kept only when owns reports the
// viewer owns the offered repo. The result is nil when nothing is visible.
func (i *Idea) OffersVisibleTo(owns func(repoID string) bool) []Offer {
	var out []Offer
	for _, o := range i.Offers {
		if o.Status != OfferPending || owns(o.RepoID) {
			out = append(out, o)
		}
	}
	return out
}

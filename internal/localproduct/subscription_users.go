package localproduct

func (c Config) actorIDs() []string {
	if c.SubscriptionUsers == nil {
		return []string{c.Profile.ActorUserID}
	}
	return c.SubscriptionUsers.Actors()
}

func (c Config) allowsActor(actor string) bool {
	if c.SubscriptionUsers == nil {
		return actor == c.Profile.ActorUserID
	}
	return c.SubscriptionUsers.Allows(actor)
}

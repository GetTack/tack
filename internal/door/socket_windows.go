package door

// restrictSocket n'a rien à faire : la socket est dans le profil du compte,
// que les autres ne peuvent pas ouvrir.
func restrictSocket(string) error { return nil }

package code

import "os"

func q() { _ = os.Setenv("GODEBUG", "tlsmlkem=0") }

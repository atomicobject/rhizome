//go:build !unix

package hosted

func privateDir(string) error { return ErrDenied }

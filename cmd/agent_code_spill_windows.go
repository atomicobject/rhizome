//go:build windows

package cmd

func tempSpillDirName() string {
	return "rhizome-" + spillDirName
}

func verifyPrivateDir(string) error {
	return nil
}

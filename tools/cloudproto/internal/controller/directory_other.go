//go:build !unix

package controller

import "github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"

func privateDir(string) error { return hosted.ErrDenied }

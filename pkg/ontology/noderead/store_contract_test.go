package noderead

import semdb "github.com/atomicobject/rhizome/pkg/store"

var _ ReadStore = (*semdb.Store)(nil)

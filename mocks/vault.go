package mocks

import (
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/mock"
)

type VaultManager struct {
	mock.Mock
}

func (m *VaultManager) DefaultName() (string, error) {
	args := m.Called()
	return args.String(0), args.Error(1)
}

func (m *VaultManager) SetDefaultName(name string) error {
	args := m.Called(name)
	return args.Error(0)
}

func (m *VaultManager) Path() (string, error) {
	args := m.Called()
	return args.String(0), args.Error(1)
}

func (m *VaultManager) Definition() (obsidian.VaultDefinition, error) {
	args := m.Called()
	if args.Get(0) == nil {
		return obsidian.VaultDefinition{}, args.Error(1)
	}
	if def, ok := args.Get(0).(obsidian.VaultDefinition); ok {
		return def, args.Error(1)
	}
	return obsidian.VaultDefinition{}, args.Error(1)
}

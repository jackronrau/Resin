package pinport

import "errors"

var (
	ErrNotFound           = errors.New("pinport: binding not found")
	ErrIPOccupied         = errors.New("pinport: IP already bound")
	ErrPortInUse          = errors.New("pinport: port already bound")
	ErrPortUnavailable    = errors.New("pinport: port unavailable")
	ErrPortRangeExhausted = errors.New("pinport: port range exhausted")
	ErrInvalidArgument    = errors.New("pinport: invalid argument")
	ErrBindingUnavailable = errors.New("pinport: binding missing, disabled, or switched")
	ErrNoNodes            = errors.New("pinport: no usable nodes for the bound IP")
)

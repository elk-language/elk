package value

import (
	"fmt"

	"github.com/ericlagergren/decimal"
)

var BigDecimalClass *Class // ::Std::BigDecimal

// Elk's BigDecimal value
type BigDecimal decimal.Big

var _ Reference = &BigDecimal{}

func (*BigDecimal) Class() *Class {
	return BigDecimalClass
}

func (*BigDecimal) DirectClass() *Class {
	return BigDecimalClass
}

func (*BigDecimal) SingletonClass() *Class {
	return nil
}

func (f *BigDecimal) CopyReference() Reference {
	return f
}

func (f *BigDecimal) InstanceVariables() *InstanceVariables {
	return nil
}

func (f *BigDecimal) ToValue() Value {
	return Ref(f)
}

func (f *BigDecimal) Error() string {
	return f.Inspect()
}

func (f *BigDecimal) Inspect() string {

	return fmt.Sprintf("%sbf", f.AsGoBigDecimal().Text('g', -1))
}

func (f *BigDecimal) ToString() String {

	return String(fmt.Sprintf("%s", f.AsGoBigDecimal().Text('g', -1)))
}

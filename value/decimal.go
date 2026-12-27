package value

import (
	"fmt"
	"strings"

	"github.com/ericlagergren/decimal"
)

// Elk's Decimal value
type Decimal decimal.Big

var _ Reference = &Decimal{}

var DecimalClass *Class // ::Std::Decimal

func NewDecimal(s string) *Decimal {
	trimmedStr := strings.Trim(s, "0")

	newDecimal := decimal.WithPrecision()
	newDecimal.SetString(s)
	return ToElkDecimal(newDecimal)
}

func decimalConstructor(class *Class) Value {
	return NewDecimal("0").ToValue()
}

func (*Decimal) Class() *Class {
	return DecimalClass
}

func (*Decimal) DirectClass() *Class {
	return DecimalClass
}

func (*Decimal) SingletonClass() *Class {
	return nil
}

func (d *Decimal) CopyReference() Reference {
	return d
}

func (d *Decimal) InstanceVariables() *InstanceVariables {
	return nil
}

func (d *Decimal) ToValue() Value {
	return Ref(d)
}

func (d *Decimal) Error() string {
	return d.Inspect()
}

func (d *Decimal) Inspect() string {
	return fmt.Sprintf("Std::Decimal(%q)", d.AsGoDecimal().String())
}

func (d *Decimal) ToString() String {
	return String(d.AsGoDecimal().String())
}

// Convert Go's decimal.Big values to Elk's Decimal values.
func ToElkDecimal(d *decimal.Big) *Decimal {
	return (*Decimal)(d)
}

// Convert Elk's Decimal values to Go's decimal.Big values.
// Does a cast without any checks.
func (d *Decimal) AsGoDecimal() *decimal.Big {
	return (*decimal.Big)(d)
}

// Counts the number of decimal digits in the string.
func CountDecimalDigits(str string) int {
	var count int
charLoop:
	for _, char := range str {
		switch char {
		case '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
			count++
		case 'e', 'p':
			break charLoop
		}
	}

	return count
}

func initDecimal() {
	DecimalClass = NewClassWithOptions(ClassWithConstructor(decimalConstructor))
	StdModule.AddConstantString("Decimal", Ref(DecimalClass))
	RegisterNativeClass("Std::Decimal", "value.DecimalClass")
}

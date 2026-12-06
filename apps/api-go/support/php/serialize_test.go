package php_test

import (
	"testing"

	"app/support/php"
)

// The texts are what PHP 8.4's serialize() writes for the same values.

func TestValuesAreSerializedAsPHPSerializesThem(t *testing.T) {
	object := php.NewObject()
	object.Set("name", "x")
	object.Set("7", php.Int(1))
	for _, case_ := range []struct {
		value php.Value
		want  string
	}{
		{"JBSWY3DPEHPK3PXP", `s:16:"JBSWY3DPEHPK3PXP";`},
		{"héllo", `s:6:"héllo";`},
		{`["a-b","c\"d"]`, `s:14:"["a-b","c\"d"]";`},
		{"", `s:0:"";`},
		{nil, `N;`},
		{true, `b:1;`},
		{php.Int(-42), `i:-42;`},
		{php.List{"a", php.Int(2)}, `a:2:{i:0;s:1:"a";i:1;i:2;}`},
		{object, `a:2:{s:4:"name";s:1:"x";i:7;i:1;}`},
	} {
		got, err := php.Serialize(case_.value)
		if err != nil || got != case_.want {
			t.Errorf("%#v is serialized as %q (%v), PHP writes %q", case_.value, got, err, case_.want)
		}
		back, err := php.Unserialize(case_.want)
		if err != nil {
			t.Errorf("%q does not unserialize: %v", case_.want, err)

			continue
		}
		if again, _ := php.Serialize(back); again != case_.want {
			t.Errorf("%q comes back as %q", case_.want, again)
		}
	}
}

func TestWhatPHPWouldNotUnserializeIsRefused(t *testing.T) {
	for _, text := range []string{"", "s:5:\"abc\";", "s:3:\"abc\"", "s:3:\"abc\";x", "i:1.5;", "b:2;", "d:0.5;", "O:8:\"stdClass\":0:{}", "a:1:{i:0;s:1:\"a\";", "N"} {
		if _, err := php.Unserialize(text); err == nil {
			t.Errorf("%q unserializes", text)
		}
	}
	if _, err := php.Serialize(php.Float(0.5)); err == nil {
		t.Error("a float is serialized")
	}
	if _, err := php.UnserializeString("i:1;"); err == nil {
		t.Error("an integer is read as a string")
	}
}

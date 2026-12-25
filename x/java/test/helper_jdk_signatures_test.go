package test

import (
	"testing"

	"github.com/CodMac/arch-lens-dep-analyzer/x/java/helper"
)

// TestKnownJdkReturnType 锁定外部标准库返回类型知识表的关键条目：
// 拆箱方法、Object/Throwable/String/集合常用方法、静态解析工厂。
// 表项错/漏会让实参类型推断退化 unknown，重载消歧按声明顺序误选。
func TestKnownJdkReturnType(t *testing.T) {
	cases := []struct {
		recv, method, want string
	}{
		{"Integer", "intValue", "int"},
		{"Long", "longValue", "long"},
		{"Short", "shortValue", "short"},
		{"Byte", "byteValue", "byte"},
		{"Float", "floatValue", "float"},
		{"Double", "doubleValue", "double"},
		{"Character", "charValue", "char"},
		{"Boolean", "booleanValue", "boolean"},
		{"Integer", "parseInt", "int"},
		{"Long", "parseLong", "long"},
		{"Integer", "valueOf", "Integer"},
		{"Object", "toString", "String"},
		{"Object", "hashCode", "int"},
		{"Object", "getClass", "java.lang.Class"},
		{"Throwable", "getStackTrace", "java.lang.StackTraceElement[]"},
		{"Exception", "getMessage", "String"},
		{"String", "length", "int"},
		{"String", "charAt", "char"},
		{"String", "getBytes", "byte[]"},
		{"java.util.List<? extends Agent>", "size", "int"},
		{"java.util.Map<String,Integer>", "isEmpty", "boolean"},
	}
	for _, c := range cases {
		got, ok := helper.KnownJdkReturnType(c.recv, c.method)
		if !ok || got != c.want {
			t.Errorf("KnownJdkReturnType(%q, %q) = %q,%v want %q", c.recv, c.method, got, ok, c.want)
		}
	}

	// 泛型元素类型无法从接收者文本稳定推断，必须保持 unknown 而非猜测。
	for _, c := range []struct{ recv, method string }{
		{"java.util.List<String>", "get"},
		{"java.util.Map<String,Integer>", "put"},
	} {
		if got, ok := helper.KnownJdkReturnType(c.recv, c.method); ok {
			t.Errorf("KnownJdkReturnType(%q, %q) = %q, %v; 泛型元素应保持 unknown", c.recv, c.method, got, ok)
		}
	}
}

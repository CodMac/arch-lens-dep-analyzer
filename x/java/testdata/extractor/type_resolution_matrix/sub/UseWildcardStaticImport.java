package com.example.rel.typeres.sub;

import static com.example.rel.typeres.Base.*;

/**
 * 覆盖「通配静态导入的嵌套类型」：`import static Base.*` 后以简单名引用成员类型。
 * 静态按需导入与显式静态导入在类型位置应同权（JLS §7.5.4）。
 */
public class UseWildcardStaticImport {

    private Inner wildInner;          // 通配静态导入的成员类型
    private Outer2 wildOuter;         // 通配静态导入的成员类型

    int useWildcardInner() {
        return wildInner.hello();
    }

    int useWildcardNested() {
        return new Outer2.Nested2().n2();
    }
}

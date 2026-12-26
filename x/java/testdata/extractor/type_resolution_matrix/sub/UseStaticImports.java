package com.example.rel.typeres.sub;

import com.example.rel.typeres.Base;

import static com.example.rel.typeres.Base.Inner;
import static com.example.rel.typeres.Base.Outer2;

/**
 * 覆盖「静态导入的嵌套类型」：显式静态导入与通配静态导入（类型位置）。
 */
public class UseStaticImports {

    private Inner explicitInner;      // import static Base.Inner
    private Outer2 wildcardOuter;     // import static Base.Outer2
    private Outer2.Nested2 nested2;   // 点分嵌套

    int useExplicit() {
        return explicitInner.hello();
    }

    int useNested() {
        return nested2.n2();
    }

    Base.Inner directQualified() {
        return explicitInner;          // 全限定嵌套类型
    }
}

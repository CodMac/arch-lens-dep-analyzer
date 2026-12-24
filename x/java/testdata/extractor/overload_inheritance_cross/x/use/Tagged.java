package x.use;

import x.base.SubMarker;

// 只 import 直接父接口 SubMarker，不 import 其上层的 x.base.Marker。
public class Tagged implements SubMarker {
}

package com.example.rel.annotation_import_collision;

/**
 * 本包内的内部注解类型，用于验证「单类型导入指向内部注解」时
 * ResolveAnnotationTarget 仍能正确解析回内部元素（IsFormExternal=false）。
 */
public @interface MyMarker {
}

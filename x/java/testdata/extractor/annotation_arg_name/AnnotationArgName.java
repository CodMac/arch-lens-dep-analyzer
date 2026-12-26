package com.example.rel.use.annotationargname;

@interface MagicFlags {
	int[] flags();
}

public class AnnotationArgName {
	static final int A = 1;
	static final int B = 2;
	static final int[] flags = {A, B};

	@MagicFlags(flags = {A, B})
	void annotated() {
	}
}

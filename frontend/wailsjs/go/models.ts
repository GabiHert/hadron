export namespace voice {
	
	export class Binding {
	    workspace_id: string;
	    card_id?: string;
	    label: string;
	
	    static createFrom(source: any = {}) {
	        return new Binding(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.workspace_id = source["workspace_id"];
	        this.card_id = source["card_id"];
	        this.label = source["label"];
	    }
	}
	export class ConversationState {
	    state: string;
	    binding?: Binding;
	    level: number;
	    grace?: number;
	    heard?: string;
	    note?: string;
	    error?: string;
	
	    static createFrom(source: any = {}) {
	        return new ConversationState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.state = source["state"];
	        this.binding = this.convertValues(source["binding"], Binding);
	        this.level = source["level"];
	        this.grace = source["grace"];
	        this.heard = source["heard"];
	        this.note = source["note"];
	        this.error = source["error"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}


import type {ComponentPropsWithRef} from 'react';
import {Icon,type IconName} from './Icon';
export function Button({icon,label,children,className='',...props}:ComponentPropsWithRef<'button'>&{icon?:IconName;label?:string}){
 return <button type="button" className={`button ${className}`} {...(label?{'aria-label':label,title:label}:{})} {...props}>{icon&&<Icon name={icon}/>} {children}</button>;
}

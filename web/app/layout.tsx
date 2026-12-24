import type { ReactNode } from 'react';
import './style.css';
import './hardware.css';
export const metadata={title:'Harnessdoctor · Session monitor',description:'Live operational state of coding harnesses',icons:{icon:'/mark.svg'}};
export default function Layout({children}:{children:ReactNode}){return <html lang="en"><body>{children}</body></html>}
